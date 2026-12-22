package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The key that stored a plan cannot approve it by taking its own signature of the storing
// away: a plan that no key is known to have stored has no approval that counts.
func TestAKeyDoesNotApproveItsOwnPlanByRemovingItsSignature(t *testing.T) {
	rt := &runContext{}

	rule := "{summary: add: 0} | {summary: add: >0, approvals: {min: 1}}"
	r := newPolicyRoot(t, rt, map[string]string{"ok_first": rule})
	if text, code := r.apply(t, rt); code != 0 {
		t.Fatalf("storing the policy: exit %d\n%s", code, text)
	}
	_, dan := person(t, r.ids, "dan")
	ada := r.ada.AsReader().String()
	access := filepath.Join(r.dir, ".pravo", "access")
	writeReaders(t, access, ada, dan)
	if text, code := runPravo(t, rt, r.dir, "protect", "rewrap", "--yes"); code != 0 {
		t.Fatalf("rewrap: exit %d\n%s", code, text)
	}
	writeReaders(t, access, ada+" role:writer", dan+" role:writer")
	r.declare(t, map[string]string{"ok_first": rule}, "a")
	text, code := runPravo(t, rt, r.dir, "--identity", "ada", "plan", "--store")
	id := regexp.MustCompile(`plan-[0-9a-f]+`).FindString(text)
	if code != 0 || id == "" {
		t.Fatalf("plan --store: exit %d\n%s", code, text)
	}
	if text, code := runPravo(t, rt, r.dir, "--identity", "ada", "plan", "approve", id); code != 0 {
		t.Fatalf("ada approves: exit %d\n%s", code, text)
	}
	sigs, err := filepath.Glob(filepath.Join(r.dir, "pravo.state", "plans", id+".sig-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(sigs) != 1 {
		t.Fatalf("signatures of the storing: %v", sigs)
	}
	if err := os.Remove(sigs[0]); err != nil {
		t.Fatal(err)
	}
	text, code = runPravo(t, rt, r.dir, "--identity", "ada", "apply", id, "--auto-approve")
	if code != 5 || !strings.Contains(text, "No valid signature says who stored the plan") {
		t.Fatalf("an apply approved by its writer: exit %d\n%s", code, text)
	}
}
