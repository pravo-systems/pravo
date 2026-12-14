package config

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"cuelang.org/go/cue/parser"
)

// Mode is what a run may do through the providers.
type Mode string

const (
	// ModeRead is a run that changes nothing through a provider: a plan, a drift check,
	// the viewer. The engine refuses ApplyResourceChange in it.
	ModeRead Mode = "read"
	// ModeWrite is a run that may change what the providers manage: an apply. It is the
	// zero value's meaning, so a caller that sets no mode keeps the behaviour it had.
	ModeWrite Mode = "write"
)

func (m Mode) orWrite() Mode {
	if m == "" {
		return ModeWrite
	}
	return m
}

// Reads reports whether the mode is ModeRead.
func (m Mode) Reads() bool { return m == ModeRead }

// modeOverlayName is the file that fills $mode, laid over the package for the load. It is
// not on disk, and it is not a source of the root.
const modeOverlayName = "pravo_mode.cue"

// usesMode reports whether a file of the package mentions $mode, and returns the package
// name for the overlay. A specification that never mentions it is loaded as before.
func usesMode(dir string, names []string) (pkg string, ok bool) {
	for _, n := range names {
		path := filepath.Join(dir, n)
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if !strings.Contains(string(data), "$mode") {
			continue
		}
		f, err := parser.ParseFile(path, data, parser.PackageClauseOnly)
		if err != nil || f.PackageName() == "" {
			continue
		}
		return f.PackageName(), true
	}
	return "", false
}

// modeFile is the file laid over the package that declares $mode.
func modeFile(pkg string, m Mode) string {
	return "// Filled in by pravo: what this run may do through the providers.\n\npackage " + pkg + "\n\n$mode: " + strconv.Quote(string(m.orWrite())) + "\n"
}
