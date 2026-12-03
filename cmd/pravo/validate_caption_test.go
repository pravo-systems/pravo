package main

import (
	"strings"
	"testing"
)

// validate says, as a hint and not an error, which notes begin with a sentence that a card of the viewer cannot hold.
func TestValidateHintsAtNotesThatDoNotFitACard(t *testing.T) {
	rt := &runContext{}
	newDemoProvider(t)
	dir := demoEstate(t, rt, `
// The first sentence is much too long for the caption of a card in the viewer. Details follow.
long: $demo.#Resource.demo_server & {name: "long"}

// Short one.
short: $demo.#Resource.demo_server & {name: "short"}
`)
	text, code := runPravo(t, rt, dir, "validate")
	if code != 0 {
		t.Fatalf("validate exited %d:\n%s", code, text)
	}
	contains(t, text, "Success!", "hint: 1 note begins with a sentence that is too long", "24 characters on each of two lines for a resource, 23 for a group",
		`long: "The first sentence is much too long for the caption of a card in the viewer."`)
	if strings.Contains(text, "short:") {
		t.Errorf("a short note is listed:\n%s", text)
	}
}
