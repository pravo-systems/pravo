package report

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/pravo-systems/pravo/internal/engine"
)

// ApplyOptions are what an apply did, for its report.
type ApplyOptions struct {
	// Name is the plan that was applied: the id of a stored plan or the name of a plan
	// file. It is empty for an apply that made its own plan.
	Name string
	// Destroy says that the plan was a destroy plan.
	Destroy bool
	// Steps are the changes that the apply set out to make.
	Steps []engine.PlanTouch
	// Result is what the apply did. It is nil when nothing ran.
	Result *engine.ApplyResult
	// Err is why the apply stopped, and nil for an apply that finished.
	Err error
	// Failed are the addresses of the changes that ended in an error.
	Failed []string
	// NothingLeft says that the plan had nothing left to apply.
	NothingLeft bool
	// Left is the number of changes of the plan that remain, and Again the command that
	// applies them.
	Left  int
	Again string
	// Next says what to do with the rest of a plan whose apply stopped.
	Next string
	// Reason and Revision are the note and the commit that the plan was made with.
	Reason, Revision string
}

// Apply renders what an apply did for the summary of a job: the changes that were made,
// and for an apply that stopped, which were made, which failed and which did not start.
// The text of the error stays in the log of the run, where the values it may quote
// already are; a refusal by pravo itself (a stale plan, a lock, a policy) is repeated.
func Apply(o ApplyOptions) string {
	var b strings.Builder
	title := "pravo apply"
	if o.Destroy {
		title = "pravo destroy"
	}
	applied := map[string]bool{}
	if o.Result != nil {
		for _, a := range o.Result.Applied {
			applied[a] = true
		}
	}
	done := 0
	for _, s := range o.Steps {
		if applied[s.Addr] {
			done++
		}
	}

	switch {
	case o.Err != nil && done == 0:
		fmt.Fprintf(&b, "### %s: nothing applied\n", title)
	case o.Err != nil:
		fmt.Fprintf(&b, "### %s: stopped after %d of %s\n", title, done, countOf(len(o.Steps), "change"))
	case o.NothingLeft:
		fmt.Fprintf(&b, "### %s: nothing left to apply\n", title)
	default:
		fmt.Fprintf(&b, "### %s: %s\n", title, applyHeadline(o.Result))
	}

	var meta []string
	if o.Name != "" {
		meta = append(meta, Code(o.Name))
	}
	if o.Result != nil && o.Result.Txn != "" {
		meta = append(meta, "transaction "+Code(o.Result.Txn))
	}
	if o.Reason != "" {
		meta = append(meta, Line(o.Reason))
	}
	if o.Revision != "" {
		meta = append(meta, "at "+revision(o.Revision))
	}
	small(&b, meta)

	if o.Err != nil {
		box(&b, boxCaution, stopped(o, done))
		rows(&b, outcomeRows(o, applied), Limit-4000, "change")
		if o.Next != "" {
			fmt.Fprintf(&b, "\n%s\n", sentence(o.Next))
		}
		return b.String()
	}
	if o.NothingLeft {
		return b.String()
	}

	rows(&b, appliedRows(o.Steps), Limit-4000, "change")

	var table []fact
	if res := o.Result; res != nil {
		if n := len(res.Outputs); n > 0 {
			what := countOf(n, "output") + " recorded"
			if len(res.ChangedOutputs) > 0 {
				what += fmt.Sprintf(", %d changed: %s", len(res.ChangedOutputs), cellCodes(res.ChangedOutputs, 12))
			}
			table = append(table, fact{"Outputs", what})
		}
		if len(res.Policies) > 0 {
			var parts []string
			for i, p := range res.Policies {
				if i == 12 {
					parts = append(parts, fmt.Sprintf("and %d more", len(res.Policies)-i))
					break
				}
				change := p.Change
				if change != "new" && change != "changed" {
					change = "removed"
				}
				parts = append(parts, cellCode(p.Name)+" "+change)
			}
			table = append(table, fact{"Policies", strings.Join(parts, ", ")})
		}
		if res.Deferred > 0 {
			table = append(table, fact{"Deferred", areOf(res.Deferred, "change") + " left to the next plan"})
		}
	}
	if o.Left > 0 {
		table = append(table, fact{"Left", countOf(o.Left, "change") + " of the plan, for another apply"})
	}
	facts(&b, table)
	if o.Left > 0 && o.Again != "" {
		b.WriteString("\nApply the rest:\n")
		shell(&b, o.Again)
	}
	return b.String()
}

// applyHeadline counts what an apply did, in the words of a plan.
func applyHeadline(res *engine.ApplyResult) string {
	if res == nil {
		return "done"
	}
	var parts []string
	for _, p := range []struct {
		n    int
		what string
	}{{res.Added, "added"}, {res.Changed, "changed"}, {res.Destroyed, "destroyed"}} {
		if p.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", p.n, p.what))
		}
	}
	if len(parts) == 0 {
		return "done, no resource changed"
	}
	return strings.Join(parts, ", ")
}

// stopped is the box of an apply that stopped: what state it leaves, and why when the
// reason is pravo's own.
func stopped(o ApplyOptions, done int) string {
	var coded *engine.CodedError
	code := engine.ExitError
	if errors.As(o.Err, &coded) {
		code = coded.Code
	}
	if done == 0 {
		failed := countFailed(o)
		switch {
		case failed > 0 && len(o.Steps) > failed:
			return fmt.Sprintf("**No change was finished.** %d failed and %d did not start. The error is in the log of the run.", failed, len(o.Steps)-failed)
		case failed > 0:
			return fmt.Sprintf("**No change was finished.** %d failed. The error is in the log of the run.", failed)
		case code == engine.ExitStale, code == engine.ExitLocked, code == engine.ExitRefused:
			// pravo's own words for a plan it will not apply: they name resources and people.
			return "**Nothing was changed.** " + refusal(o.Err.Error())
		}
		return "**Nothing was applied.** The error is in the log of the run."
	}
	rest := len(o.Steps) - done
	body := fmt.Sprintf("**The environment is partly applied.** %s applied and recorded", areOf(done, "change"))
	switch failed := countFailed(o); {
	case rest > 0 && failed > 0 && rest > failed:
		body += fmt.Sprintf(", %d failed and %d did not start.", failed, rest-failed)
	case rest > 0 && failed > 0:
		body += fmt.Sprintf(" and %d failed.", failed)
	case rest > 0:
		body += fmt.Sprintf(" and %d not.", rest)
	default:
		body += "."
	}
	return body + " The error is in the log of the run."
}

// refusal is pravo's reason for a plan it will not apply: a sentence, and the list that
// some reasons carry below it.
func refusal(s string) string {
	var head string
	var items []string
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		switch {
		case l == "":
		case head == "":
			head = Line(l)
		default:
			items = append(items, "- "+Line(strings.TrimSpace(strings.TrimPrefix(l, "-"))))
		}
	}
	head = capital(head)
	if len(items) == 0 {
		return head
	}
	return head + "\n\n" + strings.Join(items, "\n")
}

// countFailed is the number of steps that ended in an error.
func countFailed(o ApplyOptions) int {
	n := 0
	for _, s := range o.Steps {
		for _, f := range o.Failed {
			if f == s.Addr {
				n++
				break
			}
		}
	}
	return n
}

// capital begins a sentence with a capital letter.
func capital(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 || r == utf8.RuneError {
		return s
	}
	return string(unicode.ToUpper(r)) + s[n:]
}

// sentence makes what a command says about the rest of a plan a sentence of Markdown.
func sentence(s string) string {
	s = strings.TrimSpace(engine.PlainText(s))
	if s == "" {
		return ""
	}
	// The commands it quotes are the only quoted words.
	parts := strings.Split(s, "\"")
	for i := range parts {
		if i%2 == 1 {
			parts[i] = Code(parts[i])
		} else {
			parts[i] = plain(parts[i])
		}
	}
	s = strings.Join(parts, "")
	s = capital(s)
	if !strings.HasSuffix(s, ".") {
		s += "."
	}
	return s
}

// stepVerb is what a plan calls the action of a step, and its mark.
func stepVerb(a engine.Action) (mark byte, verb, past string) {
	switch a {
	case engine.ActionCreate:
		return markAdd, "create", "created"
	case engine.ActionUpdate:
		return markChange, "update", "updated"
	case engine.ActionReplace:
		return markChange, "replace", "replaced"
	case engine.ActionDelete:
		return markRemove, "destroy", "destroyed"
	case engine.ActionMove:
		return markQuiet, "move", "moved"
	}
	return markQuiet, string(a), string(a)
}

// stepRank orders the steps as a plan orders its changes: the most dangerous first.
func stepRank(a engine.Action) int {
	switch a {
	case engine.ActionDelete:
		return 0
	case engine.ActionReplace:
		return 1
	case engine.ActionUpdate:
		return 2
	case engine.ActionCreate:
		return 3
	}
	return 4
}

// appliedRows are the rows of an apply that finished: the rows of its plan, done.
func appliedRows(steps []engine.PlanTouch) []row {
	list := append([]engine.PlanTouch(nil), steps...)
	sort.SliceStable(list, func(i, j int) bool { return stepRank(list[i].Action) < stepRank(list[j].Action) })
	out := make([]row, 0, len(list))
	for _, s := range list {
		mark, _, past := stepVerb(s.Action)
		out = append(out, row{mark: mark, addr: s.Addr, typ: s.Type, verb: past})
	}
	return out
}

// outcomeRows are the rows of an apply that stopped, coloured by what became of each
// change: red for one that failed, green for one that was applied, grey for one that did
// not start. When the apply could not say which change failed, the ones that were not
// applied are one group.
func outcomeRows(o ApplyOptions, applied map[string]bool) []row {
	failed := map[string]bool{}
	for _, f := range o.Failed {
		failed[f] = true
	}
	known := countFailed(o) > 0
	var bad, good, waiting []row
	for _, s := range o.Steps {
		_, verb, _ := stepVerb(s.Action)
		r := row{addr: s.Addr, typ: s.Type, verb: verb}
		switch {
		case applied[s.Addr]:
			r.mark, r.why = markAdd, "applied"
			good = append(good, r)
		case failed[s.Addr]:
			r.mark, r.why = markRemove, "failed"
			bad = append(bad, r)
		case known:
			r.mark, r.why = markQuiet, "not started"
			waiting = append(waiting, r)
		default:
			r.mark, r.why = markQuiet, "not applied"
			waiting = append(waiting, r)
		}
	}
	return append(append(bad, good...), waiting...)
}
