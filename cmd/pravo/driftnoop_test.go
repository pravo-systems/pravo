package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// A record that a read finds different only in a value the specification does not set
// is refreshed, not drift: the report says so, names the attribute, exits 0 and sends
// no event. A resource whose configured value was changed outside is drift.
func TestDriftSeparatesNoOpDifferencesFromDrift(t *testing.T) {
	rt := &runContext{}

	prov := newDemoProvider(t)
	dir := demoEstate(t, rt, "keep: $demo.#Resource.demo_server & {name: \"keep\"}\nedit: $demo.#Resource.demo_server & {name: \"edit\", size: \"small\"}\n")
	if text, code := runPravo(t, rt, dir, "apply", "--auto-approve"); code != 0 {
		t.Fatalf("apply exited %d:\n%s", code, text)
	}
	hook, url := newHook(t)

	// The id is computed: a read that finds another one differs from the record in a
	// value the specification does not set, and the plan has nothing to do about it.
	mustWrite(t, prov.dir, "reads.json", `{"keep": {"id": "srv-keep-v2"}}`)

	text, code := runPravo(t, rt, dir, "drift", "--no-write", "--plan", "--webhook", url)
	if code != 0 {
		t.Fatalf("drift with a no-op difference exited %d:\n%s", code, text)
	}
	contains(t, text, "No drift.", "1 record differed only in values the specification does not set", "keep: id", "left as it was (--no-write)")
	for _, not := range []string{"Drift.", "changed outside pravo", "now holds what was found", "Putting it right"} {
		if strings.Contains(text, not) {
			t.Errorf("the report says %q although nothing drifted:\n%s", not, text)
		}
	}
	if kinds := hook.kinds(); len(kinds) != 0 {
		t.Errorf("a no-op difference sent %v", kinds)
	}

	text, code = runPravo(t, rt, dir, "drift", "--no-write", "--markdown")
	if code != 0 || !strings.HasPrefix(text, "### pravo drift: no drift\n") {
		t.Fatalf("drift --markdown exited %d:\n%s", code, text)
	}
	contains(t, text, "<summary>1 record differs only in values the specification does not set</summary>", "# keep  demo_server  id\n")

	text, code = runPravo(t, rt, dir, "drift", "--no-write", "--json")
	if code != 0 {
		t.Fatalf("drift --json exited %d:\n%s", code, text)
	}
	var rep struct {
		Drifted  []map[string]any `json:"drifted"`
		Differed []struct {
			Addr  string
			Paths []string
		} `json:"refreshed_with_differences"`
		NeedsAction bool `json:"needs_action"`
	}
	if err := json.Unmarshal([]byte(text), &rep); err != nil {
		t.Fatal(err, text)
	}
	if rep.NeedsAction || len(rep.Drifted) != 0 || len(rep.Differed) != 1 || rep.Differed[0].Addr != "keep" || len(rep.Differed[0].Paths) != 1 || rep.Differed[0].Paths[0] != "id" {
		t.Errorf("the JSON report is %+v:\n%s", rep, text)
	}

	if text, code = runPravo(t, rt, dir, "drift", "--no-write", "--strict"); code != 2 {
		t.Errorf("--strict exited %d with a record that differed:\n%s", code, text)
	}

	// The configured size was changed outside: drift, listed apart from the other.
	mustWrite(t, prov.dir, "reads.json", `{"keep": {"id": "srv-keep-v2"}, "edit": {"size": "large"}}`)
	text, code = runPravo(t, rt, dir, "drift", "--no-write", "--plan", "--webhook", url)
	if code != 2 {
		t.Fatalf("drift exited %d:\n%s", code, text)
	}
	contains(t, text, "Drift. 1 of 2 resources changed outside pravo", "~  edit  demo_server  update", "differs in size",
		"1 record differed only in values the specification does not set", "keep: id", "pending changes of the specification")
	if kinds := hook.kinds(); len(kinds) != 1 || kinds[0] != eventDrifted {
		t.Errorf("events %v, want one %s", kinds, eventDrifted)
	}

	// Without --no-write the state is written, and a plan names what it counts.
	mustWrite(t, prov.dir, "reads.json", `{"keep": {"id": "srv-keep-v2"}}`)
	if text, code = runPravo(t, rt, dir, "drift"); code != 0 {
		t.Fatalf("drift exited %d:\n%s", code, text)
	}
	contains(t, text, "the state now holds what was found")
	prov.add(demoObject{ID: "srv-keep-v2", Name: "keep"}) // the object the record now names exists
	text, _ = runPravo(t, rt, dir, "plan", "--refresh=true")
	contains(t, text, "refreshed 2")
	if strings.Contains(text, "drifted") {
		t.Errorf("the plan counts a no-op as drift:\n%s", text)
	}
}
