package report

import (
	"fmt"
	"strings"

	"github.com/pravo-systems/pravo/internal/engine"
)

// The fewest and the most resources the graph of a plan draws, and the most unchanged dependents it
// draws beside one changed resource.
const (
	graphLeast      = 3
	graphNodes      = 36
	graphDependents = 4
)

// The colours of the graph are the ones GitHub gives a diff, dark enough to carry white
// text in its light and its dark theme. A resource that does not change has no fill.
var graphClasses = []struct{ name, style string }{
	{"create", "fill:#1a7f37,stroke:#1a7f37,color:#ffffff"},
	{"update", "fill:#9a6700,stroke:#9a6700,color:#ffffff"},
	{"replace", "fill:#bc4c00,stroke:#bc4c00,color:#ffffff"},
	{"destroy", "fill:#cf222e,stroke:#cf222e,color:#ffffff"},
	{"reached", "fill:none,stroke:#8c959f,stroke-dasharray:4 3"},
}

type graphEdge struct{ from, to string }

// A graph is how the changes of a plan connect.
type graph struct {
	// changed are the resources that change, and order their addresses as the plan lists them.
	changed map[string]engine.ChangeView
	order   []string
	// edges run from a resource to one that reads it.
	edges []graphEdge
	// reached are the resources that do not change and read one that does, and more
	// counts the ones that a changed resource has beyond those.
	reached []string
	more    map[string]int
}

// connect finds the graph of a plan: what a changed resource reads when that changes
// too, and what reads a changed resource and does not change itself.
func connect(v *engine.View) *graph {
	g := &graph{changed: map[string]engine.ChangeView{}, more: map[string]int{}}
	for _, c := range v.Changes {
		if pending(c) {
			if _, dup := g.changed[c.Addr]; !dup {
				g.order = append(g.order, c.Addr)
			}
			g.changed[c.Addr] = c
		}
	}
	seen := map[graphEdge]bool{}
	link := func(from, to string) {
		if e := (graphEdge{from, to}); from != to && !seen[e] {
			seen[e] = true
			g.edges = append(g.edges, e)
		}
	}
	for _, addr := range g.order {
		for _, dep := range g.changed[addr].Dependencies {
			if _, ok := g.changed[dep]; ok {
				link(dep, addr)
			}
		}
	}
	reached := map[string]bool{}
	for _, addr := range g.order {
		shown := 0
		for _, d := range g.changed[addr].Dependents {
			if _, ok := g.changed[d]; ok {
				link(addr, d)
				continue
			}
			if shown == graphDependents && !reached[d] {
				g.more[addr]++
				continue
			}
			if !reached[d] {
				reached[d] = true
				g.reached = append(g.reached, d)
			}
			shown++
			link(addr, d)
		}
	}
	return g
}

// drawn lists the changed resources that the graph draws: the ones that connect to
// something. Without the dependents, only a connection to another change counts.
func (g *graph) drawn(dependents bool) []string {
	connected := map[string]bool{}
	for _, e := range g.edges {
		_, from := g.changed[e.from]
		_, to := g.changed[e.to]
		if dependents || from && to {
			connected[e.from], connected[e.to] = true, true
		}
	}
	var out []string
	for _, addr := range g.order {
		if connected[addr] || dependents && g.more[addr] > 0 {
			out = append(out, addr)
		}
	}
	return out
}

// planGraph draws how the changes of a plan connect, as a diagram that GitHub renders:
// the resources that change, and the ones that do not change and read one that does.
// Data flows from left to right: an arrow runs from a resource to one that reads it. A
// change that connects to nothing is left to the rows, and a plan whose changes connect
// to nothing has no graph.
func planGraph(v *engine.View) string {
	g := connect(v)
	if len(g.edges) == 0 {
		return ""
	}
	// When the dependents do not fit, the graph keeps to the changes.
	dependents := true
	drawn := g.drawn(true)
	if len(drawn)+len(g.reached) > graphNodes {
		dependents, drawn = false, g.drawn(false)
	}
	if len(drawn) > graphNodes {
		return ""
	}
	return g.mermaid(drawn, dependents)
}

// mermaid writes the diagram of the changed resources given, with the resources they
// reach or without.
func (g *graph) mermaid(drawn []string, dependents bool) string {
	ids := map[string]string{}
	used := map[string]bool{}
	var b strings.Builder
	b.WriteString("\n```mermaid\n%%{init: {\"flowchart\": {\"curve\": \"step\", \"nodeSpacing\": 22, \"rankSpacing\": 48, \"wrappingWidth\": 640}}}%%\nflowchart LR\n")
	node := func(addr, label, class string) {
		used[class] = true
		ids[addr] = fmt.Sprintf("n%d", len(ids)+1)
		fmt.Fprintf(&b, "  %s[\"%s\"]:::%s\n", ids[addr], graphLabel(label), class)
	}
	for _, addr := range drawn {
		switch g.changed[addr].Action {
		case engine.ActionCreate:
			node(addr, "+ "+addr, "create")
		case engine.ActionUpdate:
			node(addr, "~ "+addr, "update")
		case engine.ActionReplace:
			node(addr, "± "+addr, "replace")
		default:
			node(addr, "− "+addr, "destroy")
		}
	}
	if dependents {
		for _, addr := range g.reached {
			node(addr, addr, "reached")
		}
	}
	lines := 0
	for _, e := range g.edges {
		if ids[e.from] != "" && ids[e.to] != "" {
			fmt.Fprintf(&b, "  %s --> %s\n", ids[e.from], ids[e.to])
			lines++
		}
	}
	if dependents {
		for _, addr := range drawn {
			if n := g.more[addr]; n > 0 {
				id := fmt.Sprintf("m%d", len(ids)+1)
				ids["\x00"+addr] = id
				used["reached"] = true
				fmt.Fprintf(&b, "  %s[\"%d more\"]:::reached\n  %s --> %s\n", id, n, ids[addr], id)
				lines++
			}
		}
	}
	// Two resources and an arrow say no more than their rows do.
	if lines == 0 || len(ids) < graphLeast {
		return ""
	}
	for _, c := range graphClasses {
		if used[c.name] {
			fmt.Fprintf(&b, "  classDef %s %s\n", c.name, c.style)
		}
	}
	b.WriteString("```\n")
	caption := "An arrow runs from a resource to one that reads it."
	if dependents && len(g.reached) > 0 {
		caption += " A dashed resource does not change, and reads one that does."
	}
	fmt.Fprintf(&b, "\n<sub>%s</sub>\n", caption)
	return b.String()
}

// graphLabel is a name inside the quotes of a label of the diagram, where "#" opens the
// code of a character.
func graphLabel(s string) string {
	return strings.NewReplacer("#", "#35;", "\"", "#quot;", "<", "#lt;", ">", "#gt;", "&", "#amp;", "`", "'", "\\", "#92;").Replace(clip(text(s), 48))
}
