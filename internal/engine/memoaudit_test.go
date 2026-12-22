package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"cuelang.org/go/cue"

	"github.com/pravo-systems/pravo/internal/convert"
)

// Every node that a test of this package leaves alone on the word of the plan
// memo is converted in full as well, whatever the test is about, and the two
// are compared (memoShadow). The harness gives each of its engines a memo, so
// the plans of all the tests are the plans of a command that has one.

var memoAudit struct {
	mu       sync.Mutex
	failures []string
}

func init() {
	convert.AuditAnalysis = func(v cue.Value, short, full convert.RefInfo) {
		analysisChecks.Add(1)
		if !reflect.DeepEqual(short, full) {
			memoAudit.mu.Lock()
			defer memoAudit.mu.Unlock()
			memoAudit.failures = append(memoAudit.failures, fmt.Sprintf("the analysis of %s (%v) finds %+v with its shortcuts and %+v without", v.Path(), v, short, full))
		}
	}
	pureRefsAudit = func(e *Engine, problem string) {
		pureRefsChecks.Add(1)
		if problem != "" {
			memoShadow(e, "the leaves of a body: "+problem)
		}
	}
	memoShadow = func(e *Engine, problem string) {
		if e.Root.Dir != "" {
			if text, err := os.ReadFile(filepath.Join(e.Root.Dir, "main.cue")); err == nil {
				problem += "\n  specification:\n" + string(text)
			}
		}
		memoAudit.mu.Lock()
		defer memoAudit.mu.Unlock()
		memoAudit.failures = append(memoAudit.failures, problem)
	}
}

// pureRefsChecks counts the bodies whose leaves came from the specification
// (Engine.pureRefs) and that were analysed as well.
var pureRefsChecks atomic.Int64

// analysisChecks counts the analyses that ran with their shortcuts and without.
var analysisChecks atomic.Int64

func memoAuditReport(code int) int {
	memoAudit.mu.Lock()
	defer memoAudit.mu.Unlock()
	if testing.Verbose() || len(memoAudit.failures) > 0 {
		fmt.Printf("leaf audit: %d bodies filled from the leaves of the specification and analysed as well\n", pureRefsChecks.Load())
		fmt.Printf("analysis audit: %d analyses made without their shortcuts as well\n", analysisChecks.Load())
		fmt.Printf("memo audit: %d nodes left alone by the memo and converted as well, %d differ\n", memoChecks.Load(), len(memoAudit.failures))
	}
	if len(memoAudit.failures) == 0 {
		return code
	}
	shown := memoAudit.failures
	if len(shown) > 10 {
		shown = shown[:10]
	}
	fmt.Printf("memo audit: %d failures\n%s\n", len(memoAudit.failures), strings.Join(shown, "\n"))
	if code == 0 {
		code = 1
	}
	return code
}
