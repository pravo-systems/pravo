package report

import (
	"fmt"
	"strings"

	"github.com/pravo-systems/pravo/internal/engine"
	"github.com/pravo-systems/pravo/pravo"
)

// Proposal is the plan that puts a drift right, and what its report says besides.
type Proposal struct {
	Plan    *engine.View
	Options PlanOptions
}

// Drift is the report of "pravo drift --markdown", for an issue. A proposal adds the
// plan that puts the drift right, as Plan writes it.
func Drift(rep *pravo.DriftReport, fix *Proposal) string {
	var b strings.Builder
	if len(rep.Drifted) == 0 {
		b.WriteString("### pravo drift: no drift\n")
	} else {
		fmt.Fprintf(&b, "### pravo drift: %d of %s changed outside pravo\n", len(rep.Drifted), countOf(rep.Refreshed, "resource"))
	}
	var all []row
	for _, d := range rep.Drifted {
		r := row{mark: markChange, addr: d.Addr, typ: d.Type, verb: "changed", why: strings.Join(d.Paths, ", ")}
		if d.Gone {
			r.mark, r.verb, r.why = markRemove, "gone", d.Note
		}
		if next := planWill(d.Action); next != "" {
			r.why = strings.TrimPrefix(r.why+"; "+next, "; ")
		}
		all = append(all, r)
	}
	rows(&b, all, Limit-12000, "resource")
	table := []fact{{"Read", countOf(rep.Refreshed, "resource")}}
	if rep.Pending > 0 || len(rep.Drifted) > 0 {
		table = append(table, fact{"Pending", countOf(rep.Pending, "change") + " from the specification"})
	}
	facts(&b, table)
	if n := len(rep.Differed); n > 0 {
		verb := "differ"
		if n == 1 {
			verb = "differs"
		}
		fmt.Fprintf(&b, "\n<details><summary>%s %s only in values the specification does not set</summary>\n\nThat is not drift: nothing needs to change.\n", countOf(n, "record"), verb)
		var differed []row
		for _, d := range rep.Differed {
			differed = append(differed, row{mark: markQuiet, addr: d.Addr, typ: d.Type, verb: strings.Join(d.Paths, ", ")})
		}
		rows(&b, differed, Limit-10000, "record")
		b.WriteString("\n</details>\n")
	}
	if fix != nil && fix.Plan != nil {
		b.WriteString("\n" + Plan(fix.Plan, fix.Options))
	}
	return b.String()
}

// planWill says what the next plan does about a resource that drifted.
func planWill(action string) string {
	switch engine.Action(action) {
	case engine.ActionCreate:
		return "a plan creates it again"
	case engine.ActionUpdate:
		return "a plan changes it back"
	case engine.ActionReplace:
		return "a plan replaces it"
	case engine.ActionDelete:
		return "a plan destroys it"
	}
	return ""
}

// Due is the report of "pravo drift --due --markdown": the records that were read
// because they are past their refresh age, and the ones among them that changed. read
// says how many were read, in words.
func Due(rep *engine.DueReport, read string) string {
	var b strings.Builder
	if len(rep.Drifted) == 0 {
		b.WriteString("### pravo drift: no drift\n")
	} else {
		fmt.Fprintf(&b, "### pravo drift: %d of %s changed outside pravo\n", len(rep.Drifted), countOf(len(rep.Read), "record"))
	}
	var all []row
	for _, d := range rep.Drifted {
		r := row{mark: markChange, addr: d.Addr, verb: "changed"}
		if d.Gone {
			r.mark, r.verb, r.why = markRemove, "gone", d.Note
		}
		all = append(all, r)
	}
	rows(&b, all, Limit-4000, "record")
	facts(&b, []fact{{"Read", cell(read)}})
	return b.String()
}
