package serve

import (
	"strings"
	"testing"

	"github.com/pravo-systems/pravo/internal/config"
)

// WrapCaption is wrapCaption of assets/caption.js: the cases of dev/check-caption.mjs, on the width of a card.
func TestWrapCaptionMatchesTheCard(t *testing.T) {
	for _, c := range []struct {
		text  string
		w     int
		lines string
		cut   bool
	}{
		{"The order ledger.", 24, "The order ledger.", false},
		{"The roles AI sessions sign in with.", 24, "The roles AI sessions|sign in with.", false},
		{"", 24, "", false},
		{"A pet that names the primary thing, which is a rather long sentence that goes on and on", 24, "A pet that names the|primary thing, which is…", true},
		{"Supercalifragilisticexpialidocious end", 10, "Supercali…|end", false},
		{"Takes card payments. Every order passes through it.", 23, "Takes card payments.|Every order passes…", true},
	} {
		lines, cut := WrapCaption(c.text, c.w)
		if got := strings.Join(lines, "|"); got != c.lines || cut != c.cut {
			t.Errorf("WrapCaption(%q, %d) = %q cut=%v, want %q cut=%v", c.text, c.w, got, cut, c.lines, c.cut)
		}
	}
}

// A note whose first sentence is cut on a card with no marks is listed, whole, in address order; a short one and a
// resource with no note are not, and neither is a long second sentence (the summary is the first).
func TestCaptionHintsListLongFirstSentences(t *testing.T) {
	dir := t.TempDir()
	writeSpec(t, dir, `package demo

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

// Everything that leaves the building and is seen by customers. More here.
outside: {
	// Short one.
	a: $fake.#Resource.fake_db & {name: "a"}
	// Takes card payments for every order that passes through it. Second sentence.
	b: $fake.#Resource.fake_db & {name: "b"}
	c: $fake.#Resource.fake_db & {name: "c"}
}
`)
	root, err := config.Load(dir, config.LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	got := CaptionHints(root)
	if len(got) != 2 || got[0].Name != "outside" || !got[0].Group || got[1].Name != "outside.b" || got[1].Group {
		t.Fatalf("hints: %+v", got)
	}
	if got[1].Summary != "Takes card payments for every order that passes through it." || !strings.HasSuffix(got[1].Shown, "…") {
		t.Errorf("hint: %+v", got[1])
	}
}
