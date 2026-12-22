package report

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pravo-systems/pravo/internal/engine"
	"github.com/pravo-systems/pravo/internal/state"
	"github.com/pravo-systems/pravo/pravo"
)

var updateGolden = flag.Bool("golden", false, "rewrite the golden files in testdata")

// golden compares got with testdata/name, or rewrites the file when the tests run with
// -golden. The files are the reports as GitHub gets them: paste one into a comment to
// see it drawn.
func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *updateGolden {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v; run the tests with -golden to write it", err)
	}
	// A checkout on Windows may give the file the line ends of Windows.
	if got != strings.ReplaceAll(string(want), "\r\n", "\n") {
		t.Errorf("%s differs from the golden file; run the tests with -golden to see the change in a diff.\n--- got\n%s\n--- want\n%s", name, got, want)
	}
}

var kept = time.Date(2026, 12, 15, 9, 40, 0, 0, time.UTC)

// shopPlan is the plan of a change to a small estate: it widens a security group,
// replaces a task definition, adds a bucket for logs and removes a queue.
func shopPlan() *engine.View {
	return &engine.View{
		Actor: "dana", Reason: "Widen web access (#412)", GitRevision: "4f2a91c0d3e5b6a798",
		Kinds:          []string{engine.KindResources, engine.KindOutputs, engine.KindMoves, engine.KindPolicies},
		ChangedOutputs: []string{"api_url", "log_bucket"},
		Summary:        engine.Summary{Add: 4, Change: 2, Destroy: 2, BlastRadius: 9},
		Policies:       []engine.PolicyEntry{{Name: "no-public-buckets", Digest: "ab12"}},
		Changes: []engine.ChangeView{
			{Addr: "cache.redis", Type: "aws_elasticache_cluster", Action: engine.ActionMove, MovedFrom: "cache.old"},
			{Addr: "web.sg", Type: "aws_security_group", Action: engine.ActionUpdate,
				Before:     map[string]any{"ingress": []any{"10.0.1.0/24"}, "tags": map[string]any{"team": "web"}, "name": "web"},
				After:      map[string]any{"ingress": []any{"10.0.0.0/8"}, "tags": map[string]any{"team": "platform"}, "name": "web"},
				Dependents: []string{"api.service"}},
			{Addr: "logs.bucket", Type: "aws_s3_bucket", Action: engine.ActionCreate, After: map[string]any{"bucket": "shop-logs"}},
			{Addr: "logs.policy", Type: "aws_s3_bucket_policy", Action: engine.ActionCreate, Dependencies: []string{"logs.bucket"}},
			{Addr: "api.task", Type: "aws_ecs_task_definition", Action: engine.ActionReplace, RequiresReplace: []string{"container_definitions"},
				Before:       map[string]any{"container_definitions": "v41", "cpu": 256, "family": "api"},
				After:        map[string]any{"container_definitions": "v42", "cpu": 512, "family": "api"},
				Dependencies: []string{"logs.bucket"}, Dependents: []string{"api.service"}},
			{Addr: "api.service", Type: "aws_ecs_service", Action: engine.ActionUpdate,
				Before:       map[string]any{"task_definition": "api:41", "desired_count": 3},
				After:        map[string]any{"task_definition": map[string]any{"$unknown": true}, "desired_count": 4},
				Dependencies: []string{"web.sg", "api.task", "network.subnets"}, Dependents: []string{"dns.api", "alarms.api_5xx"}},
			{Addr: "alarms.queue_depth", Type: "aws_cloudwatch_metric_alarm", Action: engine.ActionCreate},
			{Addr: "legacy.queue", Type: "aws_sqs_queue", Action: engine.ActionDelete, Before: map[string]any{"name": "legacy"}},
			{Addr: "network.vpc", Type: "aws_vpc", Action: engine.ActionNoop},
		},
	}
}

func TestPlanReports(t *testing.T) {
	stored := PlanOptions{Title: "pravo plan for prod", ID: "plan-0a1b2c3d", Expires: kept, Apply: "pravo apply plan-0a1b2c3d -t env=prod"}

	golden(t, "plan.md", Plan(shopPlan(), stored))

	waiting := stored
	waiting.Needs = []Need{{Ask: "1 approval by an admin (policy prod-changes)", Approve: "pravo plan approve plan-0a1b2c3d -t env=prod"}}
	golden(t, "plan-waiting.md", Plan(shopPlan(), waiting))

	refused := &engine.View{
		Actor: "ci", GitRevision: "9c1d77e", Kinds: []string{engine.KindResources},
		Summary: engine.Summary{Destroy: 1, BlastRadius: 3},
		Changes: []engine.ChangeView{
			{Addr: "db.main", Type: "aws_db_instance", Action: engine.ActionDelete, Dependents: []string{"api.service", "jobs.migrate"}},
		},
	}
	golden(t, "plan-refused.md", Plan(refused, PlanOptions{Title: "pravo plan for prod",
		Refused: "policy no_destroy (version 3) refuses the plan: db.main is protected and would be destroyed"}))

	golden(t, "plan-none.md", Plan(&engine.View{Actor: "ci", GitRevision: "9c1d77e"}, PlanOptions{}))

	one := &engine.View{Actor: "ci", Kinds: []string{engine.KindResources}, Summary: engine.Summary{Add: 1, BlastRadius: 1},
		Changes: []engine.ChangeView{{Addr: "hello", Type: "local_file", Action: engine.ActionCreate}}}
	golden(t, "plan-one.md", Plan(one, PlanOptions{ID: "plan-77aa01fe", Expires: kept, Apply: "pravo apply plan-77aa01fe"}))

	outputs := &engine.View{Kinds: []string{engine.KindOutputs}, ChangedOutputs: []string{"url", "name"}}
	golden(t, "plan-outputs.md", Plan(outputs, PlanOptions{ID: "plan-0a1b2c3d", Expires: kept, Apply: "pravo apply plan-0a1b2c3d"}))

	destroy := shopPlan()
	destroy.Destroy, destroy.ChangedOutputs, destroy.Policies, destroy.Kinds = true, nil, nil, []string{engine.KindResources}
	destroy.Summary = engine.Summary{Destroy: 3, BlastRadius: 3}
	destroy.Changes = []engine.ChangeView{
		{Addr: "logs.policy", Type: "aws_s3_bucket_policy", Action: engine.ActionDelete, Dependencies: []string{"logs.bucket"}},
		{Addr: "logs.bucket", Type: "aws_s3_bucket", Action: engine.ActionDelete, Dependents: []string{"logs.policy"}},
		{Addr: "legacy.queue", Type: "aws_sqs_queue", Action: engine.ActionDelete},
	}
	golden(t, "plan-destroy.md", Plan(destroy, PlanOptions{Title: "pravo plan for dev"}))

	show := PlanOptions{Title: "Stored plan plan-0a1b2c3d", ID: "plan-0a1b2c3d", Status: "pending", Apply: "pravo apply plan-0a1b2c3d -t env=prod",
		Signed: "dana (verified)", Approved: "marek (admin)",
		Needs: []Need{{Ask: "1 approval by an admin (policy prod-changes)", Have: 1, Met: true}},
		Notes: []string{Note("Promotion: none yet. prod only takes what was promoted from dev, and nobody has promoted this release yet. An apply is refused until these run, skipping a step that is already done:\n    pravo apply -t env=dev\n    pravo promote prod")}}
	golden(t, "plan-stored.md", Plan(shopPlan(), show))

	golden(t, "plan-large.md", Plan(largePlan(240), stored))
}

// largePlan is a plan of n changes: a module of services rolled out to many regions.
func largePlan(n int) *engine.View {
	v := &engine.View{Actor: "ci", GitRevision: "9c1d77e", Kinds: []string{engine.KindResources}}
	regions := []string{"eu-north-1", "eu-west-1", "us-east-1", "us-west-2", "ap-south-1", "ap-northeast-1"}
	for i := range n {
		region := regions[i%len(regions)]
		c := engine.ChangeView{Addr: fmt.Sprintf("regions[%q].service[%d].task", region, i/len(regions)), Type: "aws_ecs_task_definition", Action: engine.ActionCreate}
		switch i % 10 {
		case 3:
			c.Action, c.Before, c.After = engine.ActionUpdate, map[string]any{"cpu": 1}, map[string]any{"cpu": 2}
			v.Summary.Change++
		case 7:
			c.Action = engine.ActionDelete
			v.Summary.Destroy++
		default:
			v.Summary.Add++
		}
		v.Changes = append(v.Changes, c)
	}
	v.Summary.BlastRadius = n
	return v
}

func TestPlanNamesChangesAndNeverValues(t *testing.T) {
	v := shopPlan()
	v.Changes[1].Warnings = []string{"the argument is deprecated @everyone"}
	v.Hints = []string{"line one\nline two"}
	got := Plan(v, PlanOptions{ID: "plan-0a1b2c3d", Expires: kept, Apply: "pravo apply plan-0a1b2c3d", Refused: "policy no_destroy refuses a delete"})
	for _, want := range []string{
		"### pravo plan: 4 to add, 2 to change, 2 to destroy\n",
		"`plan-0a1b2c3d` kept until 2026-12-15 09:40 UTC · by `dana` · Widen web access (\\#412) · at 4f2a91c0d3e5b6a798",
		"> [!CAUTION]\n> **Refused by policy.** policy no\\_destroy refuses a delete",
		"- legacy.queue",
		"! api.task                 aws_ecs_task_definition      replace  forced by container_definitions; also cpu",
		"! web.sg                   aws_security_group           update   ingress, tags",
		"! api.service              aws_ecs_service              update   desired_count",
		"+ logs.bucket              aws_s3_bucket                create",
		"# cache.old → cache.redis",
		"<tr><td><b>Reach</b></td><td>9 resources: the 7 that change and 2 that depend on them</td></tr>",
		"<tr><td><b>Outputs</b></td><td><code>api_url</code> <code>log_bucket</code></td></tr>",
		"<tr><td><b>Policies</b></td><td><code>no-public-buckets</code> new</td></tr>",
		"- `web.sg`: the argument is deprecated @<span></span>everyone",
		"- line one line two",
		"```sh\npravo apply plan-0a1b2c3d\n```",
		"<!-- pravo-kinds: resources,outputs,moves,policies -->",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the report lacks %q:\n%s", want, got)
		}
	}
	for _, leak := range []string{"10.0.0.0/8", "10.0.1.0/24", "platform", "shop-logs", "v42", "api:41", "network.vpc", "512"} {
		if strings.Contains(got, leak) {
			t.Errorf("the report has %q:\n%s", leak, got)
		}
	}
	// The destroy comes first, and the first plan id is the plan's own: a program reads it.
	if strings.Index(got, "- legacy.queue") > strings.Index(got, "! api.task") {
		t.Errorf("the destroy does not come first:\n%s", got)
	}
}

// Text from outside cannot mention anybody, open a tag or a link, or break out of the
// place it is written in.
func TestTextFromOutsideStaysText(t *testing.T) {
	hostile := "@everyone <img src=x onerror=1> [x](javascript:alert(1)) a|b\n```\n# heading *bold*"
	line := Line(hostile)
	for _, bad := range []string{"@everyone", "<img", "[x](", "\n", "```", "*bold*"} {
		if strings.Contains(line, bad) {
			t.Errorf("%q survives in a line: %q", bad, line)
		}
	}
	// a backslash of the text does not take the one that keeps its bracket, and an entity stays what it says
	if got := Line(`\[x\](http://evil.example) &#64;user`); strings.Contains(got, "&#64;user") || strings.Contains(got, `\\[x`) && !strings.Contains(got, `\\\[x`) {
		t.Errorf("a link or a mention survives behind a backslash or an entity: %q", got)
	}
	if got := capital("écriture"); got != "Écriture" {
		t.Errorf("capital cut a letter in two: %q", got)
	}
	html := cell(hostile)
	for _, bad := range []string{"@everyone", "<img", "\n"} {
		if strings.Contains(html, bad) {
			t.Errorf("%q survives in a cell: %q", bad, html)
		}
	}
	v := &engine.View{Summary: engine.Summary{Add: 1}, Reason: hostile, Changes: []engine.ChangeView{
		{Addr: "a\n```\n@everyone", Type: "t`y", Action: engine.ActionCreate, Dependents: []string{"b\"]\nclick b href \"x\"", "c", "d"}},
	}}
	got := Plan(v, PlanOptions{})
	if strings.Count(got, "```") != 4 || strings.Contains(got, "\nclick") || strings.Contains(got, "@everyone <") {
		t.Errorf("a name breaks out of its block:\n%s", got)
	}
}

func TestPlanStaysUnderTheLimit(t *testing.T) {
	v := largePlan(5000)
	got := Plan(v, PlanOptions{ID: "plan-0a1b2c3d", Apply: "pravo apply plan-0a1b2c3d"})
	if len(got) > Limit {
		t.Errorf("the report has %d bytes, over %d", len(got), Limit)
	}
	if !strings.Contains(got, "more changes are not listed here") || !strings.Contains(got, "pravo apply plan-0a1b2c3d") || !strings.Contains(got, "</details>") {
		t.Errorf("the cut report lost its note, its end or the apply command:\n%s", got[len(got)-400:])
	}
}

// The graph draws the changes that connect, and nothing for a plan whose changes do not.
func TestPlanGraph(t *testing.T) {
	g := planGraph(shopPlan())
	for _, want := range []string{"flowchart LR", `["~ web.sg"]:::update`, `["± api.task"]:::replace`, `["dns.api"]:::reached`, "classDef reached"} {
		if !strings.Contains(g, want) {
			t.Errorf("the graph lacks %q:\n%s", want, g)
		}
	}
	for _, not := range []string{"legacy.queue", "alarms.queue_depth", "network.subnets", "cache.redis", "classDef destroy"} {
		if strings.Contains(g, not) {
			t.Errorf("the graph has %q, which connects to no change:\n%s", not, g)
		}
	}
	alone := &engine.View{Changes: []engine.ChangeView{{Addr: "a", Action: engine.ActionCreate}, {Addr: "b", Action: engine.ActionCreate}}}
	if g := planGraph(alone); g != "" {
		t.Errorf("changes that connect to nothing have a graph:\n%s", g)
	}
	// A resource that many read shows a few of them and counts the rest.
	hub := &engine.View{Changes: []engine.ChangeView{{Addr: "vpc", Action: engine.ActionUpdate, Dependents: []string{"a", "b", "c", "d", "e", "f", "g"}}}}
	if g := planGraph(hub); !strings.Contains(g, `["3 more"]:::reached`) || strings.Contains(g, `["e"]`) {
		t.Errorf("the graph of a hub:\n%s", g)
	}
}

func TestDriftReports(t *testing.T) {
	rep := &pravo.DriftReport{Refreshed: 41, Pending: 2, NeedsAction: true,
		Drifted: []pravo.DriftItem{
			{Addr: "db.replica", Type: "aws_db_instance", Action: "create", Gone: true},
			{Addr: "web.sg", Type: "aws_security_group", Action: "update", Paths: []string{"ingress", "tags"}},
		},
		Differed: []pravo.DriftItem{{Addr: "api.role", Type: "aws_iam_role", Action: "no-op", Paths: []string{"unique_id"}}},
	}
	golden(t, "drift.md", Drift(rep, nil))

	fix := &engine.View{Kinds: []string{engine.KindResources}, Summary: engine.Summary{Add: 1, Change: 1, BlastRadius: 2},
		Changes: []engine.ChangeView{
			{Addr: "db.replica", Type: "aws_db_instance", Action: engine.ActionCreate, Drifted: true},
			{Addr: "web.sg", Type: "aws_security_group", Action: engine.ActionUpdate, Drifted: true,
				Before: map[string]any{"ingress": "a", "tags": "x"}, After: map[string]any{"ingress": "b", "tags": "y"}},
		}}
	golden(t, "drift-proposal.md", Drift(rep, &Proposal{Plan: fix, Options: PlanOptions{Title: "pravo plan that puts them back",
		ID: "plan-5e6f7a8b", Expires: kept, Apply: "pravo apply plan-5e6f7a8b"}}))

	golden(t, "drift-none.md", Drift(&pravo.DriftReport{Refreshed: 41}, nil))

	due := &engine.DueReport{Records: 340, Due: 17, Read: []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l"},
		Drifted: []engine.DueDrift{{Addr: "logs.bucket"}, {Addr: "legacy.queue", Gone: true}}}
	golden(t, "drift-due.md", Due(due, "12 of 340 records read; 5 more are older than their refresh age."))
}

func TestDiscoveryReports(t *testing.T) {
	ran := time.Date(2026, 12, 14, 6, 0, 0, 0, time.UTC)
	item := func(id, name string, st engine.DiscoveryStatus) engine.DiscoveredItem {
		return engine.DiscoveredItem{Listed: state.Listed{Key: "id=" + id, ID: id, Name: name}, Status: st}
	}
	vms := &engine.DiscoveryView{Name: "vms", Type: "aws_instance", ProviderKey: "aws", Declared: true,
		Scope: map[string]any{"region": "eu-north-1"},
		Items: []engine.DiscoveredItem{
			item("i-0a12f3c4d5e6f7a81", "web-old", engine.Unmanaged), item("i-0b98e7d6c5b4a3921", "bastion", engine.Unmanaged),
			item("i-0c44aa55bb66cc771", "", engine.Unmanaged), item("i-0d11223344556677", "api-1", engine.Managed),
		},
		Counts: map[engine.DiscoveryStatus]int{engine.Unmanaged: 3, engine.Managed: 1},
	}
	vms.Run = &state.DiscoveryRun{Finished: ran, Actor: "ci", Items: make([]state.Listed, 4)}
	buckets := &engine.DiscoveryView{Name: "buckets", Type: "aws_s3_bucket", ProviderKey: "aws", Declared: true,
		Counts: map[engine.DiscoveryStatus]int{engine.Managed: 6, engine.Acknowledged: 1}}
	buckets.Run = &state.DiscoveryRun{Finished: ran, Actor: "ci", Items: make([]state.Listed, 7)}
	queues := &engine.DiscoveryView{Name: "queues", Type: "aws_sqs_queue", ProviderKey: "aws", Declared: true, Freshness: engine.FreshNever,
		Counts: map[engine.DiscoveryStatus]int{}}
	provider := func(v *engine.DiscoveryView) string { return v.ProviderKey }
	scope := func(v *engine.DiscoveryView) string {
		if len(v.Scope) == 0 {
			return ""
		}
		return "region=eu-north-1"
	}
	golden(t, "discover.md", Discovery([]*engine.DiscoveryView{vms, buckets, queues}, provider, scope))
	golden(t, "discover-none.md", Discovery(nil, provider, scope))
}

func TestApplyReports(t *testing.T) {
	steps := []engine.PlanTouch{
		{Addr: "aws_s3_bucket.assets", Type: "aws_s3_bucket", Action: engine.ActionCreate},
		{Addr: "aws_cloudfront_distribution.shop", Type: "aws_cloudfront_distribution", Action: engine.ActionUpdate},
		{Addr: "aws_db_instance.orders", Type: "aws_db_instance", Action: engine.ActionReplace},
		{Addr: "aws_iam_role.legacy", Type: "aws_iam_role", Action: engine.ActionDelete},
		{Addr: "aws_lambda_function.checkout", Type: "aws_lambda_function", Action: engine.ActionCreate},
	}
	done := &engine.ApplyResult{Added: 3, Changed: 1, Destroyed: 2, Txn: "20261214T101249Z-1ba181",
		Applied:        []string{"aws_s3_bucket.assets", "aws_cloudfront_distribution.shop", "aws_db_instance.orders", "aws_iam_role.legacy", "aws_lambda_function.checkout"},
		Outputs:        map[string]json.RawMessage{"url": nil, "bucket": nil, "db_endpoint": nil},
		ChangedOutputs: []string{"db_endpoint"},
		Policies:       []engine.PolicyWritten{{Name: "prod", Change: "changed"}},
	}
	golden(t, "apply.md", Apply(ApplyOptions{Name: "plan-5fa3edf5", Steps: steps, Result: done, Reason: "Ship the new checkout (#412)", Revision: "9c1d77e"}))

	part := &engine.ApplyResult{Added: 1, Changed: 1, Txn: "20261214T101250Z-4cfa7f", Applied: []string{"aws_s3_bucket.assets", "aws_cloudfront_distribution.shop"}}
	stopped := ApplyOptions{Name: "plan-5fa3edf5", Steps: steps, Result: part, Err: errors.New("aws_db_instance.orders: password hunter2 is too short"),
		Failed: []string{"aws_db_instance.orders"}, Next: "run \"pravo apply plan-5fa3edf5\" again to apply the rest", Revision: "9c1d77e"}
	text := Apply(stopped)
	golden(t, "apply-stopped.md", text)
	if strings.Contains(text, "hunter2") {
		t.Errorf("the report repeats the words of a provider:\n%s", text)
	}

	stale := ApplyOptions{Name: "plan-5fa3edf5", Err: engine.WithCode(engine.ExitStale, errors.New("saved plan is stale; run \"pravo plan\" again:\n  - the configuration changed since the plan was made (main.cue changed)\n  - aws_db_instance.orders changed in state (revision 8, plan expected 7), by @mallory")), Revision: "9c1d77e"}
	text = Apply(stale)
	golden(t, "apply-refused.md", text)
	if strings.Contains(text, "@mallory") {
		t.Errorf("the reason of a refusal can mention somebody:\n%s", text)
	}

	golden(t, "apply-part.md", Apply(ApplyOptions{Name: "prod.plan", Steps: steps[:2], Left: 3, Again: "pravo apply prod.plan",
		Result: &engine.ApplyResult{Added: 1, Changed: 1, Txn: "20261214T101251Z-0be5aa", Applied: []string{"aws_s3_bucket.assets", "aws_cloudfront_distribution.shop"}, Deferred: 1}}))
	golden(t, "apply-none.md", Apply(ApplyOptions{Name: "plan-5fa3edf5", NothingLeft: true}))

	// An apply that could not say which change failed puts the ones it did not make in one group.
	stopped.Failed = nil
	if text = Apply(stopped); !strings.Contains(text, "2 changes are applied and recorded and 3 not.") || !strings.Contains(text, "# aws_db_instance.orders            aws_db_instance              replace  not applied\n") {
		t.Errorf("the report of an apply that names no failure:\n%s", text)
	}
	// One that failed on its first change changed nothing.
	stopped.Result, stopped.Failed = &engine.ApplyResult{Txn: "t"}, []string{"aws_s3_bucket.assets"}
	if text = Apply(stopped); !strings.Contains(text, "### pravo apply: nothing applied\n") || !strings.Contains(text, "**No change was finished.** 1 failed and 4 did not start.") || !strings.Contains(text, "- aws_s3_bucket.assets") {
		t.Errorf("the report of an apply whose first change failed:\n%s", text)
	}
}
