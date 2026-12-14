package config

import (
	"path/filepath"
	"testing"

	"cuelang.org/go/cue"
)

const modeSpec = `package app

roles: {read: "ro", write: "rw"}

out: roles[$mode]
`

func modeOut(t *testing.T, r *Root) string {
	t.Helper()
	s, err := r.Value.LookupPath(cue.ParsePath("out")).String()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// A run's mode is $mode in the specification: write when the caller says nothing, and
// read when it asks for it.
func TestModeFillsDollarMode(t *testing.T) {
	dir := writeFiles(t, map[string]string{"main.cue": modeSpec})
	for _, c := range []struct {
		mode Mode
		want string
	}{{"", "rw"}, {ModeWrite, "rw"}, {ModeRead, "ro"}} {
		r, err := Load(dir, LoadOptions{Mode: c.mode})
		if err != nil {
			t.Fatal(err)
		}
		if got := modeOut(t, r); got != c.want {
			t.Errorf("mode %q: out = %q, want %q", c.mode, got, c.want)
		}
		if !r.UsesMode || r.Mode.Reads() != (c.mode == ModeRead) {
			t.Errorf("mode %q: UsesMode=%v Mode=%q", c.mode, r.UsesMode, r.Mode)
		}
		for _, f := range r.Sources {
			if filepath.Base(f) == modeOverlayName {
				t.Errorf("the overlay is a source: %s", f)
			}
		}
	}
}

// A specification that never mentions $mode loads as before, and does not use it.
func TestModeUnusedIsInvisible(t *testing.T) {
	dir := writeFiles(t, map[string]string{"main.cue": "package app\n\nout: \"x\"\n"})
	r, err := Load(dir, LoadOptions{Mode: ModeRead})
	if err != nil {
		t.Fatal(err)
	}
	if r.UsesMode || !r.Mode.Reads() {
		t.Errorf("UsesMode=%v Mode=%q", r.UsesMode, r.Mode)
	}
}
