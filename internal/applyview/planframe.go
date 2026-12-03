package applyview

import (
	"fmt"
	"sort"
	"strings"
)

// planFrame is the block drawn while a plan reads the world: a title with the time, one
// bar with what is done, what has been decided so far, and the few resources that are
// slow. The last line always says how many are being read, so the block never looks stuck.
func (v *View) planFrame() (string, int) {
	cols := min(v.cols()-1, 64)
	var b strings.Builder
	n := 0
	line := func(s string) { b.WriteString(s + "\n"); n++ }

	// title and time, the time on the right edge of the frame
	title, elapsed := "Planning", v.since(v.began)
	if v.run == "discover" {
		title = "Discovering"
	}
	line("  " + v.c(bold, title) + strings.Repeat(" ", max(2, cols-2-len(title)-len(elapsed))) + v.c(dim, elapsed))

	// the bar spans the frame, then the count
	count := fmt.Sprintf("%d of %d", v.done, v.total)
	pct := ""
	if v.total > 0 {
		pct = fmt.Sprintf("%3d%%", min(100, v.done*100/v.total))
	}
	width := max(10, min(40, cols-2-len(count)-len(pct)-4))
	fill := 0
	if v.total > 0 {
		fill = min(width, v.done*width/v.total)
	}
	bar := v.c(green, strings.Repeat("■", fill)) + v.c(dim, strings.Repeat("□", width-fill))
	s := "  " + bar + "  " + count
	if pct != "" {
		s += "  " + v.c(dim, pct)
	}
	if v.failed > 0 {
		s += "  " + v.c(red, fmt.Sprintf("%d failed", v.failed))
	}
	line(s)

	// what the plan has decided so far
	var found []string
	if v.run == "discover" {
		found = append(found, v.c(dim, fmt.Sprintf("%d objects found", v.objects)))
	}
	for _, k := range []string{"create", "update", "replace", "delete"} {
		if c := v.tally[k]; c > 0 {
			sym, color := symbol(k)
			word := map[string]string{"create": "to create", "update": "to change", "replace": "to replace", "delete": "to delete"}[k]
			found = append(found, v.c(color, fmt.Sprintf("%s %d", sym, c))+v.c(dim, " "+word))
		}
	}
	if len(found) == 0 {
		line("  " + v.c(dim, "no changes yet"))
	} else {
		line("  " + strings.Join(found, "   "))
	}

	// the resources that take long are named; the others are only counted
	fl := make([]*flight, 0, len(v.order))
	for _, a := range v.order {
		fl = append(fl, v.flying[a])
	}
	sort.SliceStable(fl, func(i, j int) bool { return fl[i].start.Before(fl[j].start) })
	named := 0
	for _, f := range fl {
		// a plan names the slow ones; the few discoveries are all named
		if named == maxSlow || v.run == "plan" && v.now().Sub(f.start) < slowAfter {
			break
		}
		spin := frames[(v.frame+named)%len(frames)]
		line(v.row(spin, cyan, f.addr, ing(f.kind), v.since(f.start), ""))
		named++
	}
	if rest := len(fl) - named; rest > 0 {
		what := "being read"
		if v.run == "discover" {
			what = "being listed"
		}
		if named > 0 {
			what = "more " + what
		}
		line("    " + v.c(dim, fmt.Sprintf("%d %s", rest, what)))
	}
	return b.String(), n
}
