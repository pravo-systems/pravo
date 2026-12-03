package serve

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pravo-systems/pravo/internal/config"
	"github.com/pravo-systems/pravo/internal/state"
)

const notesCUE = `package demo

$fake: {
	$kind:   "provider"
	$source: "example.test/x/fake"
	#Resource: {
		fake_db: {
			$kind:   "resource"
			$type:   "fake_db"
			$source: "example.test/x/fake"
			name:    string
			...
		}
	}
}

// The services customers use. Owned by payments.
//
// Deploys go through staging first.
services: {
	// Takes card payments. Every order passes through it.
	billing: $fake.#Resource.fake_db & {name: "billing"}
	orders: $fake.#Resource.fake_db & {
		name: "orders"
		$about: {
			summary: "The order ledger."
			owner:   "payments"
			runbook: "https://wiki.example/orders"
			warn:    "Replacing it drops open sessions."
		}
	}
	plain: $fake.#Resource.fake_db & {name: "plain"}
}

edge: {
	$about: "The front door."
	dns: $fake.#Resource.fake_db & {name: "dns"}
}
`

func TestNotesReachTheGraphAndTheDetail(t *testing.T) {
	dir := t.TempDir()
	writeSpec(t, dir, notesCUE)
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Acme\n\nProduction estate. Owned by platform.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(filepath.Join(dir, "pravo.state"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	tx := st.Begin("apply", "pravo apply")
	for _, a := range []string{"services.billing", "services.orders", "services.plain", "edge.dns"} {
		r := record(a, "fake_db", `{"name":"`+a+`"}`)
		if err := st.Set(r, tx.ID()); err != nil {
			t.Fatal(err)
		}
		tx.Record(a, "create", 0, r.Revision)
	}
	if err := tx.Finish("applied", "4 created", true); err != nil {
		t.Fatal(err)
	}
	p := start(t, dir, st, Options{})
	g := p.graph()
	notes := map[string]string{}
	for _, n := range g.Nodes {
		notes[n.Addr] = n.Note
	}
	if notes["services.billing"] != "Takes card payments." {
		t.Errorf("billing note = %q", notes["services.billing"])
	}
	if notes["services.orders"] != "The order ledger." {
		t.Errorf("orders note = %q", notes["services.orders"])
	}
	if notes["services.plain"] != "" {
		t.Errorf("a node with no note has %q", notes["services.plain"])
	}
	ns := map[string]*Namespace{}
	for i := range g.Namespaces {
		ns[g.Namespaces[i].Path] = &g.Namespaces[i]
	}
	if a := ns["services"].About; a == nil || a.Summary != "The services customers use." || !strings.Contains(a.Text, "Deploys go through staging first.") {
		t.Errorf("services about = %+v", a)
	}
	if a := ns["edge"].About; a == nil || a.Text != "The front door." {
		t.Errorf("edge about = %+v", a)
	}
	if r := g.Project.Readme; r == nil || r.Summary != "Acme" || !strings.Contains(r.Text, "Owned by platform") {
		t.Errorf("readme = %+v", r)
	}
	d := p.detail("services.orders")
	if d.About == nil || d.About.Owner != "payments" || d.About.Runbook != "https://wiki.example/orders" || d.About.Warn == "" {
		t.Errorf("orders detail about = %+v", d.About)
	}
	if len(d.Why) == 0 || !strings.HasPrefix(d.Why[0], "Written at main.cue:") {
		t.Errorf("why = %q", d.Why)
	}
	joined := strings.Join(d.Why, " ")
	if !strings.Contains(joined, "Created by ") {
		t.Errorf("why does not say when it was created: %q", d.Why)
	}
	if d := p.detail("services.plain"); d.About != nil {
		t.Errorf("a node with no note has about %+v", d.About)
	}
}

func TestChapterOf(t *testing.T) {
	for _, c := range []struct{ in, chapter, rest string }{
		{"[Region move] new VPC", "Region move", "new VPC"},
		{"  [Hardening]seal the state", "Hardening", "seal the state"},
		{"no chapter here", "", "no chapter here"},
		{"[] empty", "", "[] empty"},
		{"[never closed", "", "[never closed"},
		{"[" + strings.Repeat("x", 80) + "] too long", "", "[" + strings.Repeat("x", 80) + "] too long"},
		{"", "", ""},
	} {
		if ch, rest := chapterOf(c.in); ch != c.chapter || rest != c.rest {
			t.Errorf("chapterOf(%q) = %q, %q; want %q, %q", c.in, ch, rest, c.chapter, c.rest)
		}
	}
}

func TestNoteSummary(t *testing.T) {
	for in, want := range map[string]string{
		"One sentence. Two sentences.": "One sentence.",
		"No full stop":                 "No full stop",
		"Version 1.2 is out. Yes.":     "Version 1.2 is out.",
		"# Title\n\nBody text.":        "Title",
		"A line\nthat wraps. More.":    "A line that wraps.",
		strings.Repeat("word ", 60):    strings.TrimSpace(strings.Repeat("word ", 48)) + "…",
		"":                             "",
		"first paragraph\n\nsecond paragraph is ignored.": "first paragraph",
	} {
		if got := noteSummaryOf(in); got != want {
			t.Errorf("noteSummaryOf(%q) = %q; want %q", in, got, want)
		}
	}
}

const guideCUE = `package demo

$glossary: {
	"promotion flow": "The order in which a release moves through the environments."
	"bad":            5
}

$tours: "first day": [
	{at: "services", title: "Services", say: "What customers use."},
	{view: "policies", say: "The rules."},
	{at: "nowhere"},
]

no_open: {
	$kind:       "policy"
	description: "No open ports."
	why:         "An open port was used in an incident."
	fix:         "Close the port."
	docs:        "https://wiki.example/ports"
	rule: changes: [...]
}

services: {
	$about: {summary: "The services.", owner: "payments"}
}
`

func TestGlossaryToursAndPolicyExplanationsReachTheViewer(t *testing.T) {
	dir := t.TempDir()
	writeSpec(t, dir, guideCUE)
	st, err := state.Open(filepath.Join(dir, "pravo.state"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	p := start(t, dir, st, Options{})
	g := p.graph()
	if g.Project.Glossary["promotion flow"] == "" || len(g.Project.Glossary) != 1 {
		t.Errorf("glossary = %v", g.Project.Glossary)
	}
	if len(g.Project.Tours) != 1 || g.Project.Tours[0].Name != "first day" || len(g.Project.Tours[0].Steps) != 2 {
		t.Fatalf("tours = %+v", g.Project.Tours)
	}
	if s := g.Project.Tours[0].Steps[1]; s.View != "policies" || s.Say != "The rules." {
		t.Errorf("step = %+v", s)
	}
	var d Policies
	if err := json.Unmarshal(p.get("/api/policies"), &d); err != nil {
		t.Fatal(err)
	}
	if len(d.Policies) != 1 || d.Policies[0].Why != "An open port was used in an incident." || d.Policies[0].Fix != "Close the port." || d.Policies[0].Docs != "https://wiki.example/ports" {
		t.Errorf("policy = %+v", d.Policies)
	}
	for _, n := range g.Namespaces {
		if n.Path == "services" && (n.About == nil || n.About.Owner != "payments") {
			t.Errorf("group about = %+v", n.About)
		}
	}
}

func TestNoteSummaryIsCutAtAWord(t *testing.T) {
	long := strings.Repeat("The shop edge takes every request from the content network and ", 8) + "ends."
	got := noteSummaryOf(long)
	if !strings.HasSuffix(got, "…") || len([]rune(got)) > maxSummary {
		t.Fatalf("a long first sentence is cut with an ellipsis within %d runes: %d runes, %q", maxSummary, len([]rune(got)), got)
	}
	// the text before the ellipsis is whole words of the sentence
	words := map[string]bool{}
	for _, w := range strings.Fields(long) {
		words[w] = true
	}
	for _, w := range strings.Fields(strings.TrimSuffix(got, "…")) {
		if !words[w] {
			t.Errorf("%q is not a whole word of the sentence: %q", w, got)
		}
	}
	// a sentence that fits is kept whole, with its full stop, and a note with more sentences gives the first
	if got := noteSummaryOf("The order ledger. It holds every order."); got != "The order ledger." {
		t.Errorf("first sentence = %q", got)
	}
	// a word with no space in it is longer than the limit: it is cut, since nothing else can be
	if got := noteSummaryOf(strings.Repeat("x", maxSummary+50)); !strings.HasSuffix(got, "…") || len([]rune(got)) > maxSummary {
		t.Errorf("one long word: %d runes", len([]rune(got)))
	}
	// the marks of Markdown are not in a caption
	if got := noteSummaryOf("A pet that names the **primary** `thing`, see [the runbook](https://x.test/r)."); got != "A pet that names the primary thing, see the runbook." {
		t.Errorf("marks = %q", got)
	}
}

// noteProject serves a specification made of a fake provider and body, whose state holds one record for each address.
func noteProject(t *testing.T, body string, addrs ...string) *project {
	t.Helper()
	dir := t.TempDir()
	writeSpec(t, dir, notesCUE[:strings.Index(notesCUE, "// The services")]+body)
	st, err := state.Open(filepath.Join(dir, "pravo.state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	tx := st.Begin("apply", "pravo apply")
	for _, a := range addrs {
		r := record(a, "fake_db", `{"name":"`+a+`"}`)
		if err := st.Set(r, tx.ID()); err != nil {
			t.Fatal(err)
		}
		tx.Record(a, "create", 0, r.Revision)
	}
	if err := tx.Finish("applied", "created", true); err != nil {
		t.Fatal(err)
	}
	return start(t, dir, st, Options{})
}

func TestAboutSummaryIsTheCaptionAndNotTheText(t *testing.T) {
	p := noteProject(t, `
// Takes card payments.
//
// Every order passes through it. Change it with payments.
billing: $fake.#Resource.fake_db & {
	name: "billing"
	$about: {summary: "Card payments.", owner: "payments"}
}

// Only a comment.
orders: $fake.#Resource.fake_db & {name: "orders"}

ledger: $fake.#Resource.fake_db & {
	name: "ledger"
	$about: {summary: "The ledger. It has two sentences.", owner: "finance"}
}

whole: $fake.#Resource.fake_db & {
	name: "whole"
	$about: "The note itself."
}
`, "billing", "orders", "ledger", "whole")
	notes := map[string]string{}
	for _, n := range p.graph().Nodes {
		notes[n.Addr] = n.Note
	}
	if notes["billing"] != "Card payments." {
		t.Errorf("the summary of $about is the caption: %q", notes["billing"])
	}
	if notes["orders"] != "Only a comment." {
		t.Errorf("a comment alone gives its first sentence: %q", notes["orders"])
	}
	d := p.detail("billing")
	if d.About == nil || !strings.Contains(d.About.Text, "Every order passes through it.") || !strings.Contains(d.About.Text, "Takes card payments.") {
		t.Fatalf("the doc comment is the text of the note: %+v", d.About)
	}
	if strings.Contains(d.About.Text, "Card payments.") {
		t.Errorf("the summary is the caption and not part of the text: %q", d.About.Text)
	}
	if d.About.Summary != "Card payments." || d.About.Owner != "payments" {
		t.Errorf("billing about = %+v", d.About)
	}
	// with no comment the summary is the whole note, as before
	if d := p.detail("ledger"); d.About == nil || d.About.Text != "The ledger. It has two sentences." || d.About.Summary != "The ledger." || d.About.Owner != "finance" {
		t.Errorf("ledger about = %+v", d.About)
	}
	// a string $about is the note itself
	if d := p.detail("whole"); d.About == nil || d.About.Text != "The note itself." {
		t.Errorf("whole about = %+v", d.About)
	}
}

func TestCommentAboveAGuardIsTheNoteOfItsField(t *testing.T) {
	p := noteProject(t, `
$environment: {on: true}

// The roles AI sessions sign in with.
if $environment.on {
	access: {
		roles: $fake.#Resource.fake_db & {name: "roles"}
	}
}

// Zones that only exist when asked for.
for k, _ in {a: 1} {
	"zone\(k)": {dns: $fake.#Resource.fake_db & {name: "dns"}}
}

// Says nothing about either of two fields.
if $environment.on {
	left: {l: $fake.#Resource.fake_db & {name: "l"}}
	right: {r: $fake.#Resource.fake_db & {name: "r"}}
}

// The guard says this.
if $environment.on {
	// The field says this.
	own: {o: $fake.#Resource.fake_db & {name: "o"}}
}
`, "access.roles", "zonea.dns", "left.l", "right.r", "own.o")
	ns := map[string]*Namespace{}
	g := p.graph()
	for i := range g.Namespaces {
		ns[g.Namespaces[i].Path] = &g.Namespaces[i]
	}
	about := func(path string) string {
		if n := ns[path]; n != nil && n.About != nil {
			return n.About.Summary
		}
		return ""
	}
	if got := about("access"); got != "The roles AI sessions sign in with." {
		t.Errorf("access note = %q", got)
	}
	if got := about("zonea"); got != "Zones that only exist when asked for." {
		t.Errorf("a for guard: zonea note = %q", got)
	}
	if got := about("left") + about("right"); got != "" {
		t.Errorf("a guard that declares two fields gives neither a note: %q", got)
	}
	if got := about("own"); got != "The field says this." {
		t.Errorf("the comment on the field wins: %q", got)
	}
}

// A plan that pravo serve was started with, from a file, tells the warnings of the resources it changes in the same way
// that a stored plan does: the graph names them for the plan strip, and the detail of the node carries its warning.
func TestWarnShowsForAPlanFile(t *testing.T) {
	dir := t.TempDir()
	writeSpec(t, dir, notesCUE)
	st, err := state.Open(filepath.Join(dir, "pravo.state"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	tx := st.Begin("apply", "pravo apply")
	for _, a := range []string{"services.billing", "services.orders"} {
		r := record(a, "fake_db", `{"name":"`+a+`"}`)
		if err := st.Set(r, tx.ID()); err != nil {
			t.Fatal(err)
		}
		tx.Record(a, "create", 0, r.Revision)
	}
	if err := tx.Finish("applied", "2 created", true); err != nil {
		t.Fatal(err)
	}
	root, err := config.Load(dir, config.LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	fp, err := root.Fingerprint()
	if err != nil {
		t.Fatal(err)
	}
	dbType := fakeSchemas().Type("managed", "fake_db").Block.Type()
	change := func(addr string) testChange {
		r := st.Get(addr)
		return testChange{Addr: addr, Mode: "managed", Type: "fake_db", Name: addr[strings.LastIndex(addr, ".")+1:], Action: "update", ProviderKey: "fake",
			Prior: pack(t, dbType, map[string]any{"name": addr}), Planned: pack(t, dbType, map[string]any{"name": addr + "-2"}), Config: pack(t, dbType, map[string]any{"name": addr + "-2"}),
			Reasons: []string{"the specification changed since the last apply"}, PriorRevision: r.Revision, PriorGeneration: r.Generation}
	}
	pf := map[string]any{
		"format": 1, "created": time.Now().UTC(), "command": "pravo plan --out plan.pravo", "lineage": st.Lineage(),
		"config_fingerprint": fp, "providers": map[string]string{"fake": "1.0.0"}, "actor": "ci@example", "stats": map[string]any{"total": 2},
		"changes": []testChange{change("services.orders"), change("services.billing")},
	}
	data, err := json.Marshal(pf)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "plan.pravo")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	p := start(t, dir, st, Options{PlanFile: path})
	g := p.graph()
	if g.Plan == nil || g.Plan.ID != "" {
		t.Fatalf("the plan of the graph is a file's: %+v", g.Plan)
	}
	if len(g.Plan.Notes) != 1 || g.Plan.Notes[0].Addr != "services.orders" || g.Plan.Notes[0].Warn != "Replacing it drops open sessions." {
		t.Errorf("the warnings of a plan from a file = %+v", g.Plan.Notes)
	}
	d := p.detail("services.orders")
	if d.About == nil || d.About.Warn != "Replacing it drops open sessions." {
		t.Errorf("the detail carries the warning: %+v", d.About)
	}
}
