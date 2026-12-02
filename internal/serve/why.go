package serve

import (
	"fmt"
	"sort"
	"strings"
)

// why says in plain sentences why a node is in the estate, from what the viewer already knows: where it is written,
// what it is an instance of, who made it and why, what depends on it. It needs no note from an author, and an author's
// note (About) goes beside it and not in its place. A sentence is left out when its fact is not known.
func (m *model) why(mn *mnode, d *Detail) []string {
	var out []string
	switch mn.Presence {
	case "state":
		return []string{"The state records it and the specification no longer declares it, so the next apply destroys it."}
	case "spec":
		out = append(out, "Declared in the specification and not created yet: the next apply creates it.")
	}
	if src := mn.Source; src != nil {
		s := fmt.Sprintf("Written at %s:%d", src.File, src.Line)
		if ns := m.namespaces[mn.Namespace]; ns != nil {
			switch {
			case ns.Template != nil:
				s += ", in an instance of the template " + ns.Template.Title
			case ns.Definition != nil && ns.Declared != nil && refKey(ns.Definition) != refKey(ns.Declared):
				s += fmt.Sprintf(", in a group that is shaped by the definition at %s:%d", ns.Definition.File, ns.Definition.Line)
			}
		}
		out = append(out, s+".")
	}
	if made, last := madeAndChanged(d.History); made != nil {
		out = append(out, "Created"+byAndWhen(made)+reasonOf(made)+".")
		if last != nil && last != made {
			out = append(out, "Last changed"+byAndWhen(last)+reasonOf(last)+".")
		}
	}
	if mn.rec != nil && len(mn.rec.Labels) > 0 {
		keys := make([]string, 0, len(mn.rec.Labels))
		for k := range mn.rec.Labels {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if len(keys) > 4 {
			keys = keys[:4]
		}
		marks := make([]string, len(keys))
		for i, k := range keys {
			marks[i] = k
			if v := mn.rec.Labels[k]; v != "true" && v != "" {
				marks[i] = k + " " + v
			}
		}
		out = append(out, "It carries the "+plural(len(marks), "label", "labels")+" "+strings.Join(marks, ", ")+", which policies can read.")
	}
	var edges []string
	if n := len(d.UsedBy); n > 0 {
		edges = append(edges, fmt.Sprintf("%d %s on it", n, plural(n, "resource depends", "resources depend")))
	}
	if n := len(d.DependsOn); n > 0 {
		edges = append(edges, fmt.Sprintf("it reads %d %s", n, plural(n, "resource", "resources")))
	}
	if len(edges) > 0 {
		s := strings.ToUpper(edges[0][:1]) + edges[0][1:]
		if len(edges) > 1 {
			s += ", and " + edges[1]
		}
		if n := len(d.Reach); n > 0 {
			s += fmt.Sprintf("; a change here reaches %d", n)
		}
		out = append(out, s+".")
	}
	return out
}

// madeAndChanged picks the transaction that created a node and the newest one that changed it, from a history that
// lists the newest first.
func madeAndChanged(h []HistoryEntry) (made, last *HistoryEntry) {
	for i := range h {
		e := &h[i]
		if e.Status != "applied" && e.Status != "" {
			continue
		}
		if last == nil {
			last = e
		}
		if e.Action == "create" || e.Kind == "import" {
			made = e
		}
	}
	return made, last
}

func byAndWhen(e *HistoryEntry) string {
	who := e.Actor
	if who == "" {
		who = e.User
	}
	s := ""
	if who != "" {
		s = " by " + who
	}
	return s + " on " + e.Time.UTC().Format("2 Jan 2006")
}

func reasonOf(e *HistoryEntry) string {
	if e.Reason == "" {
		return ""
	}
	return ": “" + clip(strings.Join(strings.Fields(e.Reason), " "), 140) + "”"
}
