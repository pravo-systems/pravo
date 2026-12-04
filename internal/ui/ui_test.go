package ui

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/pravo-systems/pravo/internal/engine"
	"github.com/pravo-systems/pravo/internal/schema"
)

var pageType = tftypes.Object{AttributeTypes: map[string]tftypes.Type{
	"content": tftypes.String,
	"tags":    tftypes.List{ElementType: tftypes.String},
}}

func pageBlock() *schema.Schema {
	return &schema.Schema{Block: &schema.Block{Attributes: []*schema.Attribute{
		{Name: "content", TypeJSON: []byte(`"string"`), Optional: true},
		{Name: "tags", TypeJSON: []byte(`["list","string"]`), Optional: true},
	}}}
}

func page(content, tag string) tftypes.Value {
	return tftypes.NewValue(pageType, map[string]tftypes.Value{
		"content": tftypes.NewValue(tftypes.String, content),
		"tags":    tftypes.NewValue(tftypes.List{ElementType: tftypes.String}, []tftypes.Value{tftypes.NewValue(tftypes.String, tag)}),
	})
}

func render(plan *engine.Plan) string {
	var buf bytes.Buffer
	NewPrinter(&buf, true).RenderPlan(plan)
	return buf.String()
}

func TestRenderPlanKeepsMarkupCharacters(t *testing.T) {
	plan := &engine.Plan{Changes: []*engine.Change{
		{Addr: "home", Type: "local_file", Action: engine.ActionCreate, Schema: pageBlock(), Planned: page("<h1>Tom & Jerry</h1>", "<b>")},
		{Addr: "about", Type: "local_file", Action: engine.ActionUpdate, Schema: pageBlock(),
			Prior: page("<p>old & grey</p>", "<i>"), Planned: page("<p>new & bright</p>", "<i>")},
		{Addr: "gone", Type: "local_file", Action: engine.ActionDelete, Schema: pageBlock(), Prior: page("<hr>", "a&b")},
	}}
	got := render(plan)
	if strings.Contains(got, `\u00`) {
		t.Errorf("the plan escapes markup characters:\n%s", got)
	}
	for _, want := range []string{
		`content: "<h1>Tom & Jerry</h1>"`,
		`"<b>"`,
		`"<p>old & grey</p>" → "<p>new & bright</p>"`,
		`content: "<hr>"`,
		`"a&b"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the plan lacks %s:\n%s", want, got)
		}
	}
}

func TestRenderPlanOutputsKeepMarkupCharacters(t *testing.T) {
	plan := &engine.Plan{
		Changes: []*engine.Change{{Addr: "home", Type: "local_file", Action: engine.ActionCreate, Schema: pageBlock(), Planned: page("x", "y")}},
		SavedOutputs: map[string]json.RawMessage{
			"link": json.RawMessage(`"<a href=\"/\">home</a> & more"`),
			"list": json.RawMessage(`["<b>", {"k": "a&b"}]`),
		},
		EvalOutputs: []string{"link", "list"},
	}
	got := render(plan)
	if strings.Contains(got, `\u00`) {
		t.Errorf("the outputs escape markup characters:\n%s", got)
	}
	for _, want := range []string{`link: "<a href=\"/\">home</a> & more"`, `"<b>"`, `"a&b"`} {
		if !strings.Contains(got, want) {
			t.Errorf("the outputs lack %s:\n%s", want, got)
		}
	}
}

func TestRenderPlanShowsOnlyTheOutputsThatChange(t *testing.T) {
	plan := &engine.Plan{
		Changes: []*engine.Change{{Addr: "home", Type: "local_file", Action: engine.ActionCreate, Schema: pageBlock(), Planned: page("x", "y")}},
		SavedOutputs: map[string]json.RawMessage{
			"url":    json.RawMessage(`"https://new"`),
			"steady": json.RawMessage(`"unchanging"`),
			"token":  json.RawMessage(`"s3cret"`),
		},
		UnknownOutputs:   []string{"port"},
		SensitiveOutputs: map[string]bool{"token": true},
		EvalOutputs:      []string{"url", "port", "token"},
		DropOutputs:      []string{"gone"},
		OldOutputs: map[string]json.RawMessage{
			"url":  json.RawMessage(`"https://old"`),
			"gone": json.RawMessage(`7`),
		},
	}
	got := render(plan)
	for _, want := range []string{`url: "https://old" → "https://new"`, `port: (known after apply)`, `token: (sensitive)`, `gone: 7 → (removed)`, `1 output unchanged.`} {
		if !strings.Contains(got, want) {
			t.Errorf("the plan lacks %s:\n%s", want, got)
		}
	}
	for _, not := range []string{"unchanging", "s3cret"} {
		if strings.Contains(got, not) {
			t.Errorf("the plan shows %s:\n%s", not, got)
		}
	}
}

func TestRenderPlanCountsASensitiveOutputThatKeepsItsValue(t *testing.T) {
	plan := &engine.Plan{
		Changes: []*engine.Change{{Addr: "home", Type: "local_file", Action: engine.ActionCreate, Schema: pageBlock(), Planned: page("x", "y")}},
		SavedOutputs: map[string]json.RawMessage{
			"ports": json.RawMessage(`[8111, 8974]`),
		},
		SensitiveOutputs: map[string]bool{"ports": true},
		EvalOutputs:      []string{"ports"},
		// The state lays the value out differently from the plan.
		OldOutputs: map[string]json.RawMessage{"ports": engine.WrapOutput(json.RawMessage("[\n  8111,\n  8974\n]"), true)},
	}
	got := render(plan)
	if !strings.Contains(got, "Outputs: 1 output unchanged.") || strings.Contains(got, "(sensitive)") {
		t.Errorf("the plan lists an output that keeps its value:\n%s", got)
	}
}

func TestJSONToCUEKeepsMarkupCharacters(t *testing.T) {
	got := JSONToCUE([]byte(`{"html":"\u003cb\u003e Tom \u0026 Jerry","list":["\u003c/b\u003e"]}`), "")
	if strings.Contains(got, `\u00`) || !strings.Contains(got, `"<b> Tom & Jerry"`) || !strings.Contains(got, `"</b>"`) {
		t.Errorf("JSONToCUE = %s", got)
	}
}

func TestGraphLineAndClosingSentenceSayWhatWasNotRead(t *testing.T) {
	cases := []struct {
		name       string
		plan       engine.Plan
		graph      string
		closing    string
		notClosing string
	}{
		{"everything read or young",
			engine.Plan{Stats: engine.Stats{Total: 4, Skipped: 4, Refreshed: 1, Fresh: 3}},
			"Scope: planned 0 · skipped 4 · refreshed 1 · within refresh age 3",
			"No changes. Your infrastructure matches the configuration.", "not read"},
		{"one record not read",
			engine.Plan{Stats: engine.Stats{Total: 4, Skipped: 4, Refreshed: 1, Fresh: 2, NotRead: 1}},
			"Scope: planned 0 · skipped 4 · refreshed 1 · within refresh age 2 · not read 1",
			"No changes. The specification matches the state. 1 record was not read, so a change made outside pravo would not show here; run pravo drift to compare it with the infrastructure.", "Your infrastructure"},
		{"many records not read",
			engine.Plan{Stats: engine.Stats{Total: 2001, Skipped: 2001, NotRead: 2001}},
			"Scope: planned 0 · skipped 2001 · not read 2001",
			"No changes. The specification matches the state. 2001 records were not read, so a change made outside pravo would not show here; run pravo drift to compare them with the infrastructure.", "Your infrastructure"},
		{"nothing read at all",
			engine.Plan{NoRefresh: true, Stats: engine.Stats{Total: 4, Skipped: 4}},
			"Scope: planned 0 · skipped 4",
			"No changes. The specification matches the state. Nothing was read from the infrastructure.", "Your infrastructure"},
		{"records of removed resources",
			engine.Plan{Changes: []*engine.Change{{Addr: "gone", Type: "local_file", Action: engine.ActionDelete, Schema: pageBlock(), Prior: page("x", "y")}},
				Stats: engine.Stats{Total: 5, Skipped: 5, Removed: 2, Fresh: 7}},
			"Scope: planned 0 · skipped 5 · removed 2 · within refresh age 7",
			"Plan: 0 to add", "No changes"},
		{"no resource, one function called",
			engine.Plan{Stats: engine.Stats{Called: 1}},
			"Scope: called 1",
			"No changes. Your infrastructure matches the configuration.", "planned"},
		{"no resource, one ephemeral opened",
			engine.Plan{Stats: engine.Stats{Opened: 1}},
			"Scope: opened 1",
			"No changes. Your infrastructure matches the configuration.", "planned"},
		{"drift and several parts",
			engine.Plan{Changes: []*engine.Change{{Addr: "home", Type: "local_file", Action: engine.ActionCreate, Schema: pageBlock(), Planned: page("x", "y"), Drifted: true, Refreshed: true}},
				Stats: engine.Stats{Total: 2001, Reached: 2, Skipped: 1999, Refreshed: 3, NotRead: 1998}},
			"Scope: planned 2 · skipped 1999 · refreshed 3 · drifted 1 · not read 1998 (drift is counted only in the 3 read)",
			"Plan: 1 to add", "No changes"},
		{"a read that found only values the specification does not set is not drift",
			engine.Plan{Changes: []*engine.Change{
				{Addr: "home", Type: "local_file", Action: engine.ActionCreate, Schema: pageBlock(), Planned: page("x", "y")},
				{Addr: "role", Type: "aws_iam_role", Action: engine.ActionNoop, Schema: pageBlock(), Prior: page("x", "y"), Planned: page("x", "y"), Drifted: true, Refreshed: true}},
				Stats: engine.Stats{Total: 2, Reached: 2, Refreshed: 1}},
			"Scope: planned 2 · refreshed 1 · refreshed with differences in unset values 1",
			"Plan: 1 to add", "drifted"},
	}
	for _, c := range cases {
		plan := c.plan
		got := render(&plan)
		for _, want := range []string{c.graph, c.closing} {
			if !strings.Contains(got, want) {
				t.Errorf("%s: the output lacks %q:\n%s", c.name, want, got)
			}
		}
		if strings.Contains(got, c.notClosing) {
			t.Errorf("%s: the output has %q:\n%s", c.name, c.notClosing, got)
		}
	}
}

// A root with nothing to plan against a record, only variables of the
// environment, say, has no graph line to show.
func TestNoGraphLineWithoutResources(t *testing.T) {
	if got := render(&engine.Plan{}); strings.Contains(got, "Scope:") {
		t.Errorf("a root without resources has a graph line:\n%s", got)
	}
}

// A field that the plan marks as derived from a withheld attribute prints as (sensitive), whether the change creates,
// updates or deletes the resource.
func TestRenderPlanWithholdsADerivedField(t *testing.T) {
	derived := map[string]bool{"content": true}
	plan := &engine.Plan{Changes: []*engine.Change{
		{Addr: "made", Type: "local_file", Action: engine.ActionCreate, Schema: pageBlock(), Planned: page("pw=hunter22-made", "t"), Derived: derived},
		{Addr: "changed", Type: "local_file", Action: engine.ActionUpdate, Schema: pageBlock(), Prior: page("pw=hunter22-before", "t"), Planned: page("pw=hunter22-after", "t2"), Derived: derived},
		{Addr: "gone", Type: "local_file", Action: engine.ActionDelete, Schema: pageBlock(), Prior: page("pw=hunter22-gone", "t"), Derived: derived},
		{Addr: "plain", Type: "local_file", Action: engine.ActionCreate, Schema: pageBlock(), Planned: page("not a secret", "t")},
	}}
	got := render(plan)
	if strings.Contains(got, "hunter22") {
		t.Errorf("the plan shows a derived field:\n%s", got)
	}
	if !strings.Contains(got, "not a secret") {
		t.Errorf("the plan hides a field that reads nothing withheld:\n%s", got)
	}
	if !strings.Contains(got, "(sensitive)") {
		t.Errorf("the plan does not say that a field is withheld:\n%s", got)
	}
}

func TestSafeReplacesWhatMovesATerminal(t *testing.T) {
	for in, want := range map[string]string{
		"plain text":                       "plain text",
		"clear\x1b[2Jscreen":               "clear?[2Jscreen",
		"title\x1b]0;x\aend":               "title?]0;x?end",
		"two\nlines\tand\rmore":            "two lines and more",
		"bidi \u202eevil":                  "bidi ?evil",
		"fake\nApply complete! Resources:": "fake Apply complete! Resources:",
	} {
		if got := Safe(in); got != want {
			t.Errorf("Safe(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRenderPlanSaysWhenTheLastApplyDidNotFinish(t *testing.T) {
	plan := &engine.Plan{Stats: engine.Stats{Total: 1, Reached: 1}, Changes: []*engine.Change{
		{Addr: "report", Type: "local_file", Action: engine.ActionUpdate, Schema: pageBlock(),
			Prior: page("a", "x"), Planned: page("b", "x"), Reasons: []string{"the last apply of it did not finish"}},
	}}
	if got := render(plan); !strings.Contains(got, "The last apply did not finish report; apply this plan to continue") {
		t.Errorf("the plan does not say it:\n%s", got)
	}
}

func TestRenderPlanSummaryComesFirst(t *testing.T) {
	plan := &engine.Plan{Changes: []*engine.Change{
		{Addr: "page", Type: "local_file", Action: engine.ActionUpdate, Schema: pageBlock(), Prior: page("a", "x"), Planned: page("b", "x")},
		{Addr: "other.page", Type: "local_file", Action: engine.ActionCreate, Schema: pageBlock(), Planned: page("c", "y")},
		{Addr: "old", Type: "local_file", Action: engine.ActionDelete, Schema: pageBlock(), Prior: page("d", "z")},
	}}
	out := render(plan)
	i := strings.Index(out, "# page (local_file)")
	for _, want := range []string{"~  page", "+  other.page", "-  old", "update", "create", "destroy", "content"} {
		j := strings.Index(out, want)
		if j < 0 || j > i {
			t.Errorf("the summary lacks %q before the details:\n%s", want, out)
		}
	}
	if strings.Contains(strings.SplitN(out, "# page (local_file)", 2)[0], `"a"`) {
		t.Errorf("the summary has a value:\n%s", out)
	}
	one := render(&engine.Plan{Changes: plan.Changes[:1]})
	if strings.Contains(one, "update  ") {
		t.Errorf("one change needs no summary:\n%s", one)
	}
}

func TestRenderPlanFoldsUnchangedAttributesOfALargeResource(t *testing.T) {
	names := []string{"a", "b", "c", "d", "e", "f"}
	attrs := map[tftypes.Type]struct{}{}
	_ = attrs
	types := map[string]tftypes.Type{}
	var as []*schema.Attribute
	for _, n := range names {
		types[n] = tftypes.String
		as = append(as, &schema.Attribute{Name: n, TypeJSON: []byte(`"string"`), Optional: true})
	}
	obj := tftypes.Object{AttributeTypes: types}
	val := func(f string) tftypes.Value {
		m := map[string]tftypes.Value{}
		for _, n := range names {
			v := "same"
			if n == "f" {
				v = f
			}
			m[n] = tftypes.NewValue(tftypes.String, v)
		}
		return tftypes.NewValue(obj, m)
	}
	plan := &engine.Plan{Changes: []*engine.Change{{Addr: "big", Type: "t", Action: engine.ActionReplace, Schema: &schema.Schema{Block: &schema.Block{Attributes: as}}, Prior: val("x"), Planned: val("y"), PlannedCreate: val("y")}}}
	out := render(plan)
	for _, want := range []string{"… 5 unchanged", "±"} {
		if !strings.Contains(out, want) {
			t.Errorf("the plan lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, `"same"`) || strings.Contains(out, "-/+") {
		t.Errorf("the plan prints an unchanged value or the old mark:\n%s", out)
	}
}

func TestRenderPlanClipsLongValuesToTheTerminal(t *testing.T) {
	long := strings.Repeat("abcdefghij", 20)
	plan := &engine.Plan{Changes: []*engine.Change{
		{Addr: "about", Type: "local_file", Action: engine.ActionUpdate, Schema: pageBlock(),
			Prior: page(long, "x"), Planned: page("short", "x")},
		{Addr: "home", Type: "local_file", Action: engine.ActionCreate, Schema: pageBlock(), Planned: page(long, "y")},
	}}
	var buf bytes.Buffer
	p := NewPrinter(&buf, true)
	p.Width = 60
	p.RenderPlan(plan)
	for _, l := range strings.Split(buf.String(), "\n") {
		if n := utf8.RuneCountInString(l); n > 59 && strings.Contains(l, "content:") {
			t.Errorf("a line of %d columns in a terminal of 60: %q", n, l)
		}
	}
	for _, want := range []string{`→ "short"`, "…"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("the plan lacks %q:\n%s", want, buf.String())
		}
	}
	// a pipe has no width: the value stays whole
	buf.Reset()
	p.Width = 0
	p.RenderPlan(plan)
	if !strings.Contains(buf.String(), long) {
		t.Errorf("a value is clipped where the width is not known:\n%s", buf.String())
	}
}
