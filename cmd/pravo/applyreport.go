package main

import (
	"sync"

	"github.com/pravo-systems/pravo/internal/engine"
	"github.com/pravo-systems/pravo/internal/report"
)

// failures collects the resources whose change ended in an error, for the report of
// "apply --markdown": the engine names them as it goes, from several goroutines.
type failures struct {
	mu    sync.Mutex
	addrs []string
}

func (f *failures) note(ev engine.Event) {
	if ev.Phase != "error" || ev.Addr == "" {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.addrs = append(f.addrs, ev.Addr)
}

func (f *failures) list() []string {
	if f == nil {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.addrs...)
}

// applyMarkdown prints what an apply did as Markdown, with --markdown: for an apply that
// finished, and for one that stopped. The words for a person have gone to stderr.
func applyMarkdown(rt *runContext, o report.ApplyOptions) {
	if !rt.flags.Markdown {
		return
	}
	o.Failed = rt.failed.list()
	_ = emitMarkdown(report.Apply(o))
}
