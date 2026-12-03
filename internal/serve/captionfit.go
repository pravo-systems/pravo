package serve

import (
	"path/filepath"
	"sort"
	"strings"

	"cuelang.org/go/cue"

	"github.com/pravo-systems/pravo/internal/config"
)

// The room of a caption on a card of the graph, in characters, with no mark on the card. They are what
// internal/serve/web/assets/graph.js computes from the width of a card (224 px), the margins of its text and the advance of
// its monospaced face; dev/check-caption.mjs holds the same numbers, so that the two cannot drift apart. A mark on the card (a
// lock, a drift, the count of a plan) takes room from the first line, so a caption that fits here can still be cut on a card
// that carries marks, and a caption that is cut here is cut everywhere.
const (
	// ResourceCaptionLine is the width of each of the two lines of the caption of a resource.
	ResourceCaptionLine = 24
	// GroupCaptionLine is the width of each of the two lines of the caption of a group.
	GroupCaptionLine = 23
)

// CaptionHint is a note whose first sentence does not fit on its card.
type CaptionHint struct {
	// Name is the address of the resource or the path of the group.
	Name string
	// Group says that Name is a group.
	Group bool
	// Summary is the first sentence, as the viewer takes it, and Shown what the card says of it.
	Summary string
	Shown   string
}

// WrapCaption sets text on two lines of at most w characters, as the card does (wrapCaption in assets/caption.js): at a word, and
// when more than two lines are needed the second ends at a word with an ellipsis. cut says that words were left out.
func WrapCaption(text string, w int) (lines []string, cut bool) {
	words := strings.Fields(text)
	i := 0
	for n := 0; n < 2 && i < len(words); n++ {
		last := n == 1
		line := ""
		for i < len(words) {
			next := words[i]
			if line != "" {
				next = line + " " + words[i]
			}
			if len([]rune(next)) > w {
				break
			}
			line = next
			i++
		}
		if line == "" {
			r := []rune(words[i])
			line = string(r[:max(1, w-1)]) + "…"
			i++
			lines = append(lines, line)
			if last {
				return lines, i < len(words)
			}
			continue
		}
		if last && i < len(words) {
			parts := strings.Split(line, " ")
			for len(parts) > 1 && len([]rune(strings.Join(parts, " ")))+1 > w {
				parts = parts[:len(parts)-1]
			}
			line = strings.Join(parts, " ")
			if r := []rune(line); len(r)+1 > w {
				line = string(r[:max(1, w-1)])
			}
			line = strings.TrimRight(line, " .,;:!?-") + "…"
			return append(lines, line), true
		}
		lines = append(lines, line)
	}
	return lines, i < len(words)
}

// CaptionHints lists the notes of a loaded specification whose first sentence the card of its resource or group cannot hold:
// the caption would end in an ellipsis even on a card with no marks. Resources and groups are listed in address order.
func CaptionHints(root *config.Root) []CaptionHint {
	if root == nil {
		return nil
	}
	base := root.ModRoot
	if base == "" {
		base = root.Dir
	}
	ss := &specState{root: root, genDir: filepath.Join(base, "cue.mod", "gen"), allowed: map[string]bool{}}
	for _, f := range root.Sources {
		ss.allowed[filepath.Clean(f)] = true
	}
	var out []CaptionHint
	add := func(name string, group bool, p cue.Path) {
		a := ss.noteAt(p)
		if a == nil || a.Summary == "" {
			return
		}
		w := ResourceCaptionLine
		if group {
			w = GroupCaptionLine
		}
		if lines, cut := WrapCaption(a.Summary, w); cut {
			out = append(out, CaptionHint{Name: name, Group: group, Summary: a.Summary, Shown: strings.Join(lines, " ")})
		}
	}
	groups := map[string]bool{}
	for _, r := range root.Resources {
		sels := r.Path.Selectors()
		for i := 1; i < len(sels); i++ {
			g := cue.MakePath(sels[:i]...)
			if key := g.String(); !groups[key] {
				groups[key] = true
				add(key, true, g)
			}
		}
		add(r.Address(), false, r.Path)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
