package serve

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/ast"
	"cuelang.org/go/cue/parser"
	"cuelang.org/go/cue/token"
)

// About is a note that an author wrote for a person who reads the estate in the viewer: a doc comment above a
// declaration, the $about field of a resource or a group, or the README of the project. It is plain text with a
// small Markdown subset that the page draws (paragraphs, lists, code, links, headings); the server sends no markup.
// A note holds what the author typed and nothing computed from a value of the state, so it carries no secret that the
// author did not write into the specification.
type About struct {
	// Summary is the first sentence, which a graph shows on hover and a card shows as its caption.
	Summary string `json:"summary"`
	// Text is the whole note.
	Text string `json:"text"`
	// Owner, Runbook and Warn are the fields of $about besides its summary; each is empty when the author left it out.
	Owner   string `json:"owner,omitempty"`
	Runbook string `json:"runbook,omitempty"`
	// Warn is shown while a plan changes the node, and in the summary of a plan that changes it.
	Warn string `json:"warn,omitempty"`

	// whole says that the note is all that $about holds, a string, which a doc comment does not add to.
	whole bool
}

// readmeNames are the file names that the viewer takes for the README of the project, in order.
var readmeNames = []string{"README.md", "readme.md", "Readme.md"}

const (
	// maxNoteText bounds one note, in bytes. A longer one is cut at a line and says so.
	maxNoteText = 6000
	// maxSummary bounds the summary, in runes. A longer first sentence is cut at the last word that fits, with an ellipsis.
	maxSummary = 240
	// maxReadme bounds the README that is read, in bytes.
	maxReadme = 64 << 10
)

// noteSummaryOf is the first sentence of a note: up to the first full stop that ends a word or the first blank line,
// white space collapsed and the marks of Markdown that a caption cannot draw (emphasis, code, a link) taken out. A
// sentence of more than maxSummary runes is cut at a word, never inside one.
func noteSummaryOf(text string) string {
	para, _, _ := strings.Cut(strings.TrimSpace(text), "\n\n")
	para = strings.Join(strings.Fields(para), " ")
	para = strings.TrimLeft(para, "#> ")
	para = summaryMarks.ReplaceAllString(para, "$1$2$3")
	runes := []rune(para)
	for i, r := range runes {
		if (r == '.' || r == '!' || r == '?') && (i+1 == len(runes) || unicode.IsSpace(runes[i+1])) {
			runes = runes[:i+1]
			break
		}
	}
	if len(runes) <= maxSummary {
		return string(runes)
	}
	// the ellipsis takes a rune: keep the words that end within the first maxSummary-1
	head, next := runes[:maxSummary-1], runes[maxSummary-1]
	if unicode.IsSpace(next) {
		return strings.TrimRight(string(head), " ,;:-") + "…"
	}
	// the cut falls inside a word: back to the end of the one before it
	if cut := strings.LastIndexFunc(string(head), unicode.IsSpace); cut > 0 {
		return strings.TrimRight(string(head)[:cut], " ,;:-") + "…"
	}
	return string(head) + "…"
}

// summaryMarks are the marks of Markdown that the summary drops, keeping their text: **bold**, *italic*, `code` and [text](link).
var summaryMarks = regexp.MustCompile("\\*\\*([^*\\n]+)\\*\\*|`([^`\\n]+)`|\\[([^\\]\\n]+)\\]\\([^)\\s]*\\)")

// clipNote cuts a note that is too long at a line break.
func clipNote(text string) string {
	if len(text) <= maxNoteText {
		return text
	}
	cut := strings.LastIndexByte(text[:maxNoteText], '\n')
	if cut < maxNoteText/2 {
		cut = maxNoteText
	}
	return strings.TrimRight(text[:cut], " \n") + "\n\n…"
}

// newAbout makes a note from its text; it is nil for a text that holds nothing.
func newAbout(text string) *About {
	text = strings.TrimSpace(clipNote(strings.ReplaceAll(text, "\r\n", "\n")))
	if text == "" {
		return nil
	}
	return &About{Summary: noteSummaryOf(text), Text: text}
}

// docNote is the note that the doc comments of a value make, the comments that sit right above its declaration.
// Comments of a generated package are the provider's description of its schema, not an author's note, and are left out.
func (ss *specState) docNote(v cue.Value) *About {
	if !v.Exists() {
		return nil
	}
	var parts []string
	for _, cg := range v.Doc() {
		if cg == nil || cg.Pos().Filename() != "" && ss.fileKind(cg.Pos().Filename()) == "generated" {
			continue
		}
		if t := strings.TrimSpace(cg.Text()); t != "" {
			parts = append(parts, t)
		}
	}
	if len(parts) == 0 {
		// a field that is declared inside an if or a for has no comment of its own, and the comment above the guard is its note
		if f, ok := v.Source().(*ast.Field); ok {
			if t := ss.guardDoc(f.Pos()); t != "" {
				parts = append(parts, t)
			}
		}
	}
	return newAbout(strings.Join(parts, "\n\n"))
}

// guardDoc is the comment above the if or the for that declares the field at pos, when the body of the guard declares that
// field and no other: the guard exists for the field, and the comment says what it is. The comment is the note of the field
// when the field has none of its own, so that "// The roles AI sessions sign in with." above "if $environment.x {" explains
// the struct that the guard makes. A guard that declares several fields has no such field, and its comment stays where the
// author put it. Only a file of the specification is read, and not a generated one.
func (ss *specState) guardDoc(pos token.Pos) string {
	file := pos.Filename()
	if file == "" || !pos.IsValid() || ss.fileKind(file) != "file" || !ss.allowed[filepath.Clean(file)] {
		return ""
	}
	ss.guardMu.Lock()
	defer ss.guardMu.Unlock()
	docs, ok := ss.guardDocs[file]
	if !ok {
		docs = guardDocsOf(file)
		if ss.guardDocs == nil {
			ss.guardDocs = map[string]map[int]string{}
		}
		ss.guardDocs[file] = docs
	}
	return docs[pos.Offset()]
}

// guardDocsOf reads a file and maps the offset of each field that is the only one of the body of an if or a for to the
// comment above that guard.
func guardDocsOf(file string) map[int]string {
	fi, err := os.Stat(file)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxSourceFile {
		return nil
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	f, err := parser.ParseFile(file, data, parser.ParseComments)
	if err != nil {
		return nil
	}
	docs := map[int]string{}
	ast.Walk(f, func(n ast.Node) bool {
		c, ok := n.(*ast.Comprehension)
		if !ok {
			return true
		}
		body, ok := c.Value.(*ast.StructLit)
		if !ok || len(body.Elts) != 1 {
			return true
		}
		field, ok := body.Elts[0].(*ast.Field)
		if !ok {
			return true
		}
		var parts []string
		for _, cg := range ast.Comments(c) {
			if cg.Doc {
				parts = append(parts, strings.TrimSpace(cg.Text()))
			}
		}
		if t := strings.TrimSpace(strings.Join(parts, "\n\n")); t != "" {
			docs[field.Pos().Offset()] = t
		}
		return true
	}, nil)
	return docs
}

// aboutField reads $about of a value: a string is the note, a struct has the fields summary, owner, runbook and warn.
// A value that is not concrete, or not strings, is left out: it is the author's to fix, and the specification reports it.
func (ss *specState) aboutField(v cue.Value) *About {
	f := v.LookupPath(cue.MakePath(cue.Str("$about")))
	if !f.Exists() {
		return nil
	}
	if s, err := f.String(); err == nil {
		a := newAbout(s)
		if a != nil {
			a.whole = true
		}
		return a
	}
	str := func(name string) string {
		x := f.LookupPath(cue.MakePath(cue.Str(name)))
		if s, err := x.String(); err == nil {
			return strings.TrimSpace(s)
		}
		return ""
	}
	a := newAbout(str("summary"))
	if a == nil {
		a = &About{}
	}
	a.Owner, a.Runbook, a.Warn = clipLine(str("owner")), clipLine(str("runbook")), clipLine(str("warn"))
	if a.Text == "" && a.Owner == "" && a.Runbook == "" && a.Warn == "" {
		return nil
	}
	return a
}

// clipLine keeps the first line of s, at most 200 bytes.
func clipLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	if len(s) > 200 {
		s = strings.ToValidUTF8(s[:200], "") + "…"
	}
	return s
}

// noteOf is the note of the declaration at v: the doc comment and $about together. When both exist the doc comment is the
// text, the fields of $about (owner, runbook, warn) add to it, and a summary in $about is the caption and only the caption.
// A $about that is a string is the note itself and takes the place of the comment.
func (ss *specState) noteOf(v cue.Value) *About {
	doc, field := ss.docNote(v), ss.aboutField(v)
	switch {
	case field == nil:
		return doc
	case doc == nil || field.whole:
		return field
	}
	out := *field
	out.Text = doc.Text
	if field.Summary == "" {
		out.Summary = doc.Summary
	}
	return &out
}

// noteAt is noteOf for the value at a path of the specification; the caller holds no lock on the evaluation.
func (ss *specState) noteAt(p cue.Path) *About {
	if ss.root == nil || p.Err() != nil {
		return nil
	}
	return ss.noteOf(ss.root.At(p))
}

// namespaceNote is the note of the group at path. The caller holds cueMu, as the build of a model does when it links the groups.
func (ss *specState) namespaceNote(path string) *About {
	if ss.root == nil {
		return nil
	}
	ss.noteMu.Lock()
	defer ss.noteMu.Unlock()
	if a, ok := ss.nsNotes[path]; ok {
		return a
	}
	a := ss.noteAt(cue.ParsePath(path))
	ss.nsNotes[path] = a
	return a
}

// readmeOf reads the README of the project, the file README.md in its directory, as the front page of the estate.
// It reads a regular file and follows no link out of the directory.
func readmeOf(dir string) (*About, string) {
	for _, name := range readmeNames {
		path := filepath.Join(dir, name)
		fi, err := os.Lstat(path)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		buf := make([]byte, maxReadme)
		n, _ := f.Read(buf)
		_ = f.Close()
		text := strings.ToValidUTF8(string(buf[:n]), "")
		if a := newAbout(text); a != nil {
			return a, path
		}
	}
	return nil, ""
}

// noteSummary is the summary of the note of the node at addr, "" when the author wrote none.
func (ss *specState) noteSummary(addr string) string {
	if a := ss.notes[addr]; a != nil {
		return a.Summary
	}
	return ""
}

// chapterOf splits the reason of a run into its chapter and the rest. A reason that starts with a word or words in
// square brackets, "[Region move] new VPC in eu-north-1", belongs to the chapter in them; the time lapse groups the
// runs that name one chapter in a row, and shows the rest as the reason. A reason with no such start is all reason.
func chapterOf(reason string) (chapter, rest string) {
	r := strings.TrimSpace(reason)
	if !strings.HasPrefix(r, "[") {
		return "", reason
	}
	end := strings.IndexByte(r, ']')
	if end < 2 || end > 60 {
		return "", reason
	}
	chapter = strings.TrimSpace(r[1:end])
	if chapter == "" || strings.ContainsAny(chapter, "[\n") {
		return "", reason
	}
	return chapter, strings.TrimSpace(r[end+1:])
}

const (
	// maxGlossary bounds the terms of the glossary, maxTours the tours, maxTourSteps the steps of a tour and maxTourText the
	// text of a step, in bytes.
	maxGlossary   = 200
	maxTours      = 12
	maxTourSteps  = 40
	maxTourText   = 600
	maxGlossaryTx = 240
)

// readGlossary reads $glossary: a struct of terms to the sentence that explains each. A term that is not a string is left out.
func readGlossary(v cue.Value) map[string]string {
	g := v.LookupPath(cue.MakePath(cue.Str("$glossary")))
	if !g.Exists() {
		return nil
	}
	it, err := g.Fields()
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for it.Next() && len(out) < maxGlossary {
		term := strings.TrimSpace(it.Selector().Unquoted())
		text, err := it.Value().String()
		if err != nil || term == "" || strings.ContainsAny(term, "\n") {
			continue
		}
		out[term] = clipTo(text, maxGlossaryTx)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// readTours reads $tours: a struct of tour names to lists of steps. A step needs at and say; the rest is left out as it stands.
func readTours(v cue.Value) []Tour {
	t := v.LookupPath(cue.MakePath(cue.Str("$tours")))
	if !t.Exists() {
		return nil
	}
	it, err := t.Fields()
	if err != nil {
		return nil
	}
	var out []Tour
	for it.Next() && len(out) < maxTours {
		tour := Tour{Name: it.Selector().Unquoted()}
		list, err := it.Value().List()
		if err != nil {
			continue
		}
		for list.Next() && len(tour.Steps) < maxTourSteps {
			str := func(name string) string {
				s, _ := list.Value().LookupPath(cue.MakePath(cue.Str(name))).String()
				return strings.TrimSpace(s)
			}
			step := TourStep{At: str("at"), Say: clipTo(str("say"), maxTourText), Title: clipTo(str("title"), 120), View: str("view")}
			if step.Say == "" {
				continue
			}
			tour.Steps = append(tour.Steps, step)
		}
		if len(tour.Steps) > 0 {
			out = append(out, tour)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// clipTo cuts s to n bytes at a rune boundary.
func clipTo(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}
