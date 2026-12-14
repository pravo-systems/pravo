package report

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/pravo-systems/pravo/internal/engine"
)

// PlanOptions are what the report of a plan says besides the plan.
type PlanOptions struct {
	// Title is the heading; "pravo plan" when empty.
	Title string
	// ID, Expires and Apply say where the plan is stored and how to apply it.
	ID      string
	Expires time.Time
	Apply   string
	// Refused is the reason that a policy refuses the plan.
	Refused string
	// Stale are the reasons that the plan can no longer be applied.
	Stale []string
	// Status is where a stored plan stands, such as "pending" or "applied".
	Status string
	// Signed says who signed a stored plan.
	Signed string
	// Needs are the approvals that the policies ask of a stored plan.
	Needs []Need
	// Approved says who approved a stored plan.
	Approved string
	// Notes are further paragraphs of Markdown, such as the line about the
	// environment of the plan that Note writes.
	Notes []string
}

// Need is the approvals that a policy asks of a stored plan.
type Need struct {
	// Ask says what is asked, such as "1 approval by an admin (policy prod)".
	Ask string
	// Have is the number of approvals that count.
	Have int
	// Met says that the plan has them.
	Met bool
	// Approve is the command that approves the plan.
	Approve string
}

// Plan renders the plan for a comment on a pull request or the summary of a job.
func Plan(v *engine.View, o PlanOptions) string {
	var b strings.Builder
	title := o.Title
	if title == "" {
		title = "pravo plan"
	}
	all := planRows(v)
	fmt.Fprintf(&b, "### %s: %s\n", title, planHeadline(v, len(all)))

	planHead(&b, v, o)

	rows(&b, all, Limit-4000, "change")
	if g := planGraph(v); g != "" && b.Len()+len(g) < Limit-4000 {
		b.WriteString(g)
	}

	facts(&b, planFacts(v, o))

	if warned := warnings(v); warned != "" {
		b.WriteString(warned)
	}
	if len(v.Hints) > 0 {
		b.WriteString("\n")
		for _, h := range v.Hints {
			fmt.Fprintf(&b, "- %s\n", Line(h))
		}
	}
	if o.Apply != "" {
		b.WriteString("\nApply exactly these actions:\n")
		shell(&b, o.Apply)
	}
	if len(v.Kinds) > 0 {
		// For a program that reads the report: the kinds of change, one line, never shown.
		fmt.Fprintf(&b, "\n<!-- pravo-kinds: %s -->\n", strings.Join(v.Kinds, ","))
	}
	return b.String()
}

// planHead writes what stands above the rows of a plan: who made it and why in small
// print, and a box for each thing that a reader must know before the changes.
func planHead(b *strings.Builder, v *engine.View, o PlanOptions) {
	var meta []string
	if o.ID != "" {
		id := Code(o.ID)
		switch {
		case o.Status != "":
			id += " " + Line(o.Status)
		case !o.Expires.IsZero():
			id += " kept until " + o.Expires.UTC().Format("2006-01-02 15:04 MST")
		}
		meta = append(meta, id)
	}
	if v.Actor != "" {
		meta = append(meta, "by "+Code(v.Actor))
	}
	if v.Reason != "" {
		meta = append(meta, Line(v.Reason))
	}
	if v.GitRevision != "" {
		meta = append(meta, "at "+revision(v.GitRevision))
	}
	small(b, meta)

	if o.Refused != "" {
		box(b, boxCaution, "**Refused by policy.** "+lines(o.Refused))
	}
	if len(o.Stale) > 0 {
		box(b, boxWarning, "**This plan can no longer be applied.** "+lines(strings.Join(o.Stale, "\n")))
	}
	if v.Destroy {
		box(b, boxWarning, "**This plan destroys everything in the state.**")
	}
	var waiting []string
	for _, n := range o.Needs {
		if !n.Met {
			waiting = append(waiting, fmt.Sprintf("needs %s and has %d", Line(n.Ask), n.Have))
		}
	}
	if len(waiting) > 0 {
		body := "**Waiting for approval.** This plan " + names(waiting) + "."
		if cmd := o.Needs[0].Approve; cmd != "" {
			body += "\n\n```sh\n" + text(cmd) + "\n```"
		}
		box(b, boxImportant, body)
	}
	for _, n := range o.Notes {
		box(b, boxNote, n)
	}
}

// planFacts are the facts below the rows of a plan: how far it reaches, the outputs and
// the policies that change, and who signed and approved a stored plan.
func planFacts(v *engine.View, o PlanOptions) []fact {
	var table []fact
	if changed := changedCount(v); v.Summary.BlastRadius > changed && changed > 0 {
		table = append(table, fact{"Reach", reach(changed, v.Summary.BlastRadius-changed)})
	}
	if len(v.ChangedOutputs) > 0 {
		table = append(table, fact{"Outputs", cellCodes(v.ChangedOutputs, 12)})
	}
	if len(v.Policies) > 0 {
		var parts []string
		for i, p := range v.Policies {
			if i == 12 {
				parts = append(parts, fmt.Sprintf("and %d more", len(v.Policies)-i))
				break
			}
			parts = append(parts, cellCode(p.Name)+" "+policyChange(p))
		}
		table = append(table, fact{"Policies", strings.Join(parts, ", ")})
	}
	if o.Signed != "" {
		table = append(table, fact{"Signed", cell(o.Signed)})
	}
	var met []string
	for _, n := range o.Needs {
		if n.Met {
			met = append(met, fmt.Sprintf("needs %s and has %d", cell(n.Ask), n.Have))
		}
	}
	if o.Approved != "" || len(met) > 0 {
		html := cell(o.Approved)
		if len(met) > 0 {
			html = strings.TrimPrefix(html+"; "+names(met), "; ")
		}
		table = append(table, fact{"Approved", html})
	}
	return table
}

// reach says how far the changes go: the resources that change, and the ones that
// depend on them, directly or through another.
func reach(changed, dependents int) string {
	if changed == 1 {
		return fmt.Sprintf("%s: the one that changes and %d that depend on it", countOf(1+dependents, "resource"), dependents)
	}
	return fmt.Sprintf("%s: the %d that change and %d that depend on them", countOf(changed+dependents, "resource"), changed, dependents)
}

// planHeadline says what the plan does, after the title. Only a plan with nothing to
// do reads "no changes": a program tells the two apart by these words.
func planHeadline(v *engine.View, rows int) string {
	s := v.Summary
	switch {
	case s.Add+s.Change+s.Destroy > 0 || rows > 0:
		return fmt.Sprintf("%d to add, %d to change, %d to destroy", s.Add, s.Change, s.Destroy)
	case len(v.Kinds) == 0 && len(v.Policies) == 0:
		return "no changes"
	}
	var kinds []string
	for _, k := range v.Kinds {
		if k != engine.KindResources {
			kinds = append(kinds, k)
		}
	}
	if len(kinds) == 0 && len(v.Policies) > 0 {
		kinds = []string{engine.KindPolicies}
	}
	if len(kinds) == 0 {
		return "0 to add, 0 to change, 0 to destroy"
	}
	return "only " + names(kinds) + " change"
}

// revision writes a git revision. GitHub links the hash of a commit that the
// repository has, when it stands as plain text.
var commitHash = regexp.MustCompile(`^[0-9a-f]{7,40}$`)

func revision(rev string) string {
	if commitHash.MatchString(rev) {
		return rev
	}
	return Code(rev)
}

// lines is text of several lines from outside, such as the verdicts of several
// policies: one line stays a sentence, more become a list.
func lines(s string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, Line(l))
		}
	}
	if len(out) <= 1 {
		return strings.Join(out, "")
	}
	return "\n\n- " + strings.Join(out, "\n- ")
}

func policyChange(p engine.PolicyEntry) string {
	switch {
	case p.Digest == "":
		return "removed"
	case p.Base == 0:
		return "new"
	}
	return "changed"
}

// rank orders the rows of a plan: what a reviewer must not miss comes first. Within a
// rank the rows keep the order of the plan.
func rank(c engine.ChangeView) int {
	switch {
	case c.Applied:
		return 9
	case c.Imported && c.Action == engine.ActionNoop:
		return 6
	}
	switch c.Action {
	case engine.ActionDelete:
		return 0
	case engine.ActionReplace:
		return 1
	case engine.ActionUpdate:
		return 2
	case engine.ActionCreate:
		return 3
	case engine.ActionMove:
		return 5
	case engine.ActionRead:
		return 7
	case engine.ActionDefer:
		return 8
	}
	return 10
}

// listed reports whether the report of a plan has a row for the change.
func listed(c engine.ChangeView) bool {
	switch c.Action {
	case engine.ActionCreate, engine.ActionUpdate, engine.ActionReplace, engine.ActionDelete, engine.ActionMove, engine.ActionDefer:
		return true
	case engine.ActionRead:
		return c.Deferred
	case engine.ActionNoop:
		return c.Imported
	}
	return false
}

// pending reports whether the change is one that the apply still makes to an object.
func pending(c engine.ChangeView) bool {
	switch c.Action {
	case engine.ActionCreate, engine.ActionUpdate, engine.ActionReplace, engine.ActionDelete:
		return !c.Applied
	}
	return false
}

func changedCount(v *engine.View) int {
	n := 0
	for _, c := range v.Changes {
		if pending(c) || (c.Action == engine.ActionRead && c.Deferred && !c.Applied) {
			n++
		}
	}
	return n
}

// planRows is one row for each change of the plan, in names only. The marks and the
// words are the ones of the summary that "pravo plan" prints on a terminal.
func planRows(v *engine.View) []row {
	var list []engine.ChangeView
	for _, c := range v.Changes {
		if listed(c) {
			list = append(list, c)
		}
	}
	sort.SliceStable(list, func(i, j int) bool { return rank(list[i]) < rank(list[j]) })
	out := make([]row, 0, len(list))
	for _, c := range list {
		r := row{addr: c.Addr, typ: c.Type}
		switch {
		case c.Action == engine.ActionMove:
			r.mark, r.verb = markQuiet, "move"
			if c.MovedFrom != "" {
				r.addr = c.MovedFrom + " → " + c.Addr
			}
		case c.Imported && c.Action == engine.ActionNoop:
			r.mark, r.verb = markQuiet, "import"
		case c.Action == engine.ActionCreate:
			r.mark, r.verb = markAdd, "create"
		case c.Action == engine.ActionUpdate:
			r.mark, r.verb = markChange, "update"
		case c.Action == engine.ActionReplace:
			r.mark, r.verb = markChange, "replace"
		case c.Action == engine.ActionDelete:
			r.mark, r.verb = markRemove, "destroy"
		case c.Action == engine.ActionRead:
			r.mark, r.verb = markQuiet, "read at apply"
		case c.Action == engine.ActionDefer:
			r.mark, r.verb = markQuiet, "deferred"
		}
		r.why = why(c)
		if c.Applied {
			r.mark, r.why = markPlain, "already applied"
		}
		out = append(out, r)
	}
	return out
}

// why names what makes a change, never a value: the attributes that force a
// replacement, then the others that differ.
func why(c engine.ChangeView) string {
	var parts []string
	switch c.Action {
	case engine.ActionUpdate:
		if keys := changedKeys(c.Before, c.After); len(keys) > 0 {
			parts = append(parts, some(keys, 5))
		}
	case engine.ActionReplace:
		forced := map[string]bool{}
		for _, k := range c.RequiresReplace {
			forced[k] = true
		}
		var also []string
		for _, k := range changedKeys(c.Before, c.After) {
			if !forced[k] {
				also = append(also, k)
			}
		}
		if len(c.RequiresReplace) > 0 {
			parts = append(parts, "forced by "+some(c.RequiresReplace, 4))
		}
		if len(also) > 0 {
			parts = append(parts, "also "+some(also, 3))
		}
	}
	if c.Drifted {
		parts = append(parts, "drifted")
	}
	return strings.Join(parts, "; ")
}

// some joins at most a number of names and counts the rest.
func some(list []string, most int) string {
	if len(list) <= most {
		return strings.Join(list, ", ")
	}
	return fmt.Sprintf("%s +%d", strings.Join(list[:most], ", "), len(list)-most)
}

// warnings lists what the providers warn of, each under the resource it is about.
func warnings(v *engine.View) string {
	var b strings.Builder
	n := 0
	for _, c := range v.Changes {
		if len(c.Warnings) == 0 || !listed(c) {
			continue
		}
		if n == 8 {
			b.WriteString("- and more\n")
			break
		}
		fmt.Fprintf(&b, "- %s: %s\n", Code(c.Addr), Line(strings.Join(c.Warnings, "; ")))
		n++
	}
	if n == 0 {
		return ""
	}
	return "\nThe provider warns:\n\n" + b.String()
}

// changedKeys lists the top-level attributes whose value differs between the
// recorded and the planned object.
func changedKeys(before, after any) []string {
	b, _ := before.(map[string]any)
	a, _ := after.(map[string]any)
	seen := map[string]bool{}
	var keys []string
	for k, av := range a {
		seen[k] = true
		if m, ok := av.(map[string]any); ok && m["$unknown"] == true {
			continue // not known until the apply, so not a change the plan can name
		}
		if !sameData(b[k], av) {
			keys = append(keys, k)
		}
	}
	for k, bv := range b {
		if !seen[k] && bv != nil {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

// sameData compares decoded values as the plan does: the report names no change that a
// plan does not make, so a null and an empty collection are one value here as well.
func sameData(a, b any) bool {
	x, errx := json.Marshal(a)
	y, erry := json.Marshal(b)
	return errx == nil && erry == nil && engine.SameAttributes(x, y)
}
