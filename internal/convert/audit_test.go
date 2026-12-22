package convert

import (
	"fmt"
	"os"
	"reflect"
	"sync"
	"testing"

	"cuelang.org/go/cue"
)

// Every analysis of every test of this package runs with its shortcuts and
// without, and the two find the same.
func TestMain(m *testing.M) {
	var mu sync.Mutex
	n, failed := 0, 0
	AuditAnalysis = func(v cue.Value, short, full RefInfo) {
		mu.Lock()
		defer mu.Unlock()
		n++
		if !reflect.DeepEqual(short, full) {
			failed++
			fmt.Printf("the analysis of %s (%v) finds %+v with its shortcuts and %+v without\n", v.Path(), v, short, full)
		}
	}
	code := m.Run()
	if testing.Verbose() {
		fmt.Printf("analysis audit: %d analyses made without their shortcuts as well, %d differ\n", n, failed)
	}
	if failed > 0 && code == 0 {
		code = 1
	}
	os.Exit(code)
}
