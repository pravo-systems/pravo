package ui

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/pravo-systems/pravo/internal/engine"
)

const (
	summaryMaxRows = 50 // rows before "and N more"
	summaryMaxAddr = 60
	summaryMaxType = 26
)

// summarySymbol is the mark of a change on its summary row. It is the one that the
// apply draws, so a plan and the apply that follows it read alike.
func summarySymbol(c *engine.Change) (sym, color, verb string) {
	switch {
	case c.Action == engine.ActionMove:
		return "→", Cyan, "move"
	case c.Imported && c.Action == engine.ActionNoop:
		return "=", Cyan, "import"
	}
	switch c.Action {
	case engine.ActionCreate:
		return "+", Green, "create"
	case engine.ActionUpdate:
		return "~", Yellow, "update"
	case engine.ActionReplace:
		return "±", Yellow, "replace"
	case engine.ActionDelete:
		return "-", Red, "destroy"
	case engine.ActionRead:
		return "<=", Cyan, "read"
	case engine.ActionDefer:
		return "?", Dim, "deferred"
	}
	return " ", "", "unchanged"
}

// summaryHeader opens the plan: the line that says what follows, and the summary.
func (p *Printer) summaryHeader(changes []*engine.Change) {
	p.Println("pravo will perform the following actions:")
	p.renderSummary(changes)
}

// renderSummary prints one row for each change, before the detail of each: the
// address, the kind of resource, what happens to it and, for a change in place
// or a replacement, what makes it. Nothing here is a value of the resource, only
// the names of its attributes, so it holds nothing that a plan withholds.
func (p *Printer) renderSummary(all []*engine.Change) {
	// a read of a data source is not a change; the details say it will be read
	var rows []Row
	for _, c := range all {
		if c.Action == engine.ActionRead {
			continue
		}
		sym, color, verb := summarySymbol(c)
		rows = append(rows, Row{Sym: sym, Color: color, Addr: summaryAddr(c), Type: c.Type, Verb: verb, Why: changeWhy(c)})
	}
	if len(rows) < 2 {
		return
	}
	p.Println()
	p.Rows(rows)
}

// Row is one line of a table of changes: the mark of the change, the address, the kind of
// resource, what happens and, dimmed, what makes it.
type Row struct {
	Sym, Color, Addr, Type, Verb, Why string
}

// Rows prints the rows in columns that fit the terminal. Nothing in a row is a value of a
// resource, only names.
func (p *Printer) Rows(rows []Row) {
	aw, tw, vw := 0, 0, 8
	for _, r := range rows {
		aw = max(aw, utf8.RuneCountInString(r.Addr))
		tw = max(tw, utf8.RuneCountInString(r.Type))
		vw = max(vw, utf8.RuneCountInString(r.Verb))
	}
	aw, tw = min(aw, summaryMaxAddr), min(tw, summaryMaxType)
	// the room that is left for the reason: marks, address, type, verb and the gaps
	room := p.width() - (2 + 2 + 1 + aw + 2 + tw + 2 + vw + 2) - 1
	for i, r := range rows {
		if i == summaryMaxRows {
			p.Println(p.C(Dim, fmt.Sprintf("    and %d more", len(rows)-summaryMaxRows)))
			break
		}
		line := fmt.Sprintf("  %s %s  %s  %s", p.C(r.Color, padRunes(r.Sym, 2)), padRunes(clipRunes(r.Addr, aw), aw), p.C(Dim, padRunes(clipRunes(r.Type, tw), tw)), padRunes(r.Verb, vw))
		if r.Why != "" && room > 8 {
			line += "  " + p.C(Dim, clipRunes(r.Why, room))
		}
		p.Println(strings.TrimRight(line, " "))
	}
}

// summaryAddr is the address of a row: a move says where from.
func summaryAddr(c *engine.Change) string {
	if c.Action == engine.ActionMove && c.MovedFrom != "" {
		return c.MovedFrom + " → " + c.Addr
	}
	return c.Addr
}

// width is the columns that a line is fitted to.
func (p *Printer) width() int {
	if p.Width > 20 {
		return p.Width
	}
	return 100
}

// changeWhy names what makes a change: the attributes that differ, and for a
// replacement the ones that force it first.
func changeWhy(c *engine.Change) string {
	switch c.Action {
	case engine.ActionUpdate, engine.ActionReplace:
	default:
		return ""
	}
	forced := map[string]bool{}
	var names []string
	for _, ap := range c.RequiresReplace {
		steps := ap.Steps()
		if len(steps) == 0 {
			continue
		}
		if n, ok := steps[0].(tftypes.AttributeName); ok && !forced[string(n)] {
			forced[string(n)] = true
			names = append(names, string(n))
		}
	}
	for _, n := range differing(c) {
		if !forced[n] {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return ""
	}
	return strings.Join(names, ", ")
}

// differing lists the attributes that the configuration changes: not the ones that
// are only known after the apply, which follow from others.
func differing(c *engine.Change) []string {
	after := c.Planned
	if c.Action == engine.ActionReplace && c.PlannedCreate.Type() != nil {
		after = c.PlannedCreate
	}
	var before, planned map[string]tftypes.Value
	if c.Prior.IsNull() || after.IsNull() || !c.Prior.IsFullyKnown() {
		return nil
	}
	if c.Prior.As(&before) != nil || after.As(&planned) != nil {
		return nil
	}
	var out []string
	for k, v := range planned {
		if !v.IsKnown() {
			continue
		}
		if b, ok := before[k]; !ok || !b.Equal(v) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func padRunes(s string, w int) string {
	if n := utf8.RuneCountInString(s); n < w {
		return s + strings.Repeat(" ", w-n)
	}
	return s
}

func clipRunes(s string, w int) string {
	if utf8.RuneCountInString(s) <= w {
		return s
	}
	if w < 2 {
		return ""
	}
	r := []rune(s)
	return string(r[:w-1]) + "…"
}
