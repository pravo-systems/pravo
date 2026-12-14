package report

import (
	"fmt"
	"strings"

	"github.com/pravo-systems/pravo/internal/engine"
	"github.com/pravo-systems/pravo/internal/state"
)

// adoptShown is the most commands that adopt an object a discovery shows in the open.
const adoptShown = 6

// Discovery is the report of "pravo discover show --markdown", for an issue: for each
// discovery its counts and the unmanaged objects, with the command that adopts each.
// provider and scope say, in words, which provider a discovery asks and in what scope.
func Discovery(views []*engine.DiscoveryView, provider, scope func(*engine.DiscoveryView) string) string {
	if len(views) == 0 {
		return "### pravo discover: no discoveries\n\nThe specification has no discoveries.\n"
	}
	var b strings.Builder
	for i, v := range views {
		if i > 0 {
			b.WriteString("\n")
		}
		n := v.Counts[engine.Unmanaged]
		if v.Freshness == engine.FreshNever {
			fmt.Fprintf(&b, "### pravo discover %s: not run yet\n", Line(v.Name))
		} else if n == 0 {
			fmt.Fprintf(&b, "### pravo discover %s: nothing unmanaged\n", Line(v.Name))
		} else {
			fmt.Fprintf(&b, "### pravo discover %s: %d unmanaged\n", Line(v.Name), n)
		}
		meta := []string{Code(v.Type) + " via " + Code(provider(v))}
		if s := scope(v); s != "" {
			meta = append(meta, "scope "+Code(s))
		}
		if v.Run != nil {
			last := "last run " + v.Run.Finished.UTC().Format("2006-01-02 15:04 MST")
			if v.Run.Actor != "" {
				last += " by " + Code(v.Run.Actor)
			}
			meta = append(meta, last)
		}
		small(&b, meta)
		name := engine.ShellWord(v.Name)
		switch v.Freshness {
		case engine.FreshNever:
			box(&b, boxWarning, "**Nothing is known yet.** Run it once:\n\n```sh\npravo discover "+name+"\n```")
			continue
		case engine.FreshBroken:
			box(&b, boxCaution, "**Cannot run.** "+Line(v.ScopeErr))
		case engine.FreshStale:
			box(&b, boxWarning, "**The scope changed since the last run**, which answers the old one.\n\n```sh\npravo discover "+name+"\n```")
		case engine.FreshUndeclared:
			box(&b, boxNote, "The specification has no discovery of this name. This is what its last run found.")
		}
		if v.Run == nil {
			continue
		}
		if v.Run.Status == state.RunTruncated {
			box(&b, boxWarning, fmt.Sprintf("**The list was cut off** at the limit of %d, so there may be more.", v.Limit))
		}
		if v.Unreadable > 0 {
			box(&b, boxWarning, fmt.Sprintf("%s of type %s could not be read, so what they manage may be listed as unmanaged.", countOf(v.Unreadable, "record"), Code(v.Type)))
		}
		items := v.Unmanaged()
		var all []row
		var adopt []string
		for _, it := range items {
			lead, label := it.ID, it.Name
			if it.ID == it.Key && label != "" {
				lead, label = label, ""
			}
			all = append(all, row{mark: markChange, addr: lead, verb: label})
			adopt = append(adopt, "pravo discover adopt "+name+" "+engine.ShellWord(it.ID))
		}
		budget := Limit - 4000
		rows(&b, all, budget/2, "object")
		var counts []string
		for _, st := range []engine.DiscoveryStatus{engine.Unmanaged, engine.Adopting, engine.Acknowledged, engine.Managed} {
			counts = append(counts, fmt.Sprintf("%d %s", v.Counts[st], st))
		}
		facts(&b, []fact{{"Found", countOf(len(v.Run.Items), "object") + ": " + strings.Join(counts, ", ")}})
		if len(adopt) == 0 {
			continue
		}
		// The commands take as much room as the objects: both halves stay in the report.
		for len(adopt) > 0 && b.Len()+len(strings.Join(adopt, "\n")) > budget {
			adopt = adopt[:len(adopt)-1]
		}
		switch {
		case len(adopt) == 0:
		case len(adopt) <= adoptShown && len(adopt) == len(items):
			b.WriteString("\nAdopt an object into the specification:\n")
			shell(&b, adopt...)
		default:
			fmt.Fprintf(&b, "\n<details><summary>The commands that adopt %s</summary>\n", theseOf(len(adopt), len(items)))
			shell(&b, adopt...)
			b.WriteString("\n</details>\n")
		}
	}
	return b.String()
}

func theseOf(n, all int) string {
	if n == all {
		return "them"
	}
	return fmt.Sprintf("the first %d", n)
}
