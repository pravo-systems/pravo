package serve

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/ast"
	"cuelang.org/go/cue/format"
	"cuelang.org/go/cue/literal"
	"cuelang.org/go/cue/parser"
	"cuelang.org/go/cue/token"

	"github.com/pravo-systems/pravo/internal/config"
	"github.com/pravo-systems/pravo/internal/schema"
	"github.com/pravo-systems/pravo/internal/sensitivity"
)

// The pen of the drawing board changes resources that the specification has: it sets and unsets fields of the struct a
// resource is written in, or removes the resource, in the file where it is written. It works on the bytes of that file
// and splices only what changes, so the comments and the layout of the rest stay as they were. A resource that is not
// written as one field of one file of the project (a template's, a loop's, one written in two places) is not changed
// here: the board says where it is written.

// BoardEditable is the answer of GET /api/board/edit: a resource, a data source, an output or another thing of the
// specification as the pen can change it.
type BoardEditable struct {
	Version int    `json:"version"`
	Addr    string `json:"addr"`
	// Kind is the kind of the board: resource, data, ephemeral, output, env, and so on.
	Kind     string `json:"kind,omitempty"`
	Type     string `json:"type,omitempty"`
	Provider string `json:"provider,omitempty"`
	// File and Line say where it is written; Base is the digest of that file, which a change is made against.
	File string `json:"file,omitempty"`
	Line int    `json:"line,omitempty"`
	Base string `json:"base,omitempty"`
	// Values are its fields as written: a text for a plain string, a wire for a reference to another resource, else CUE.
	Values map[string]BoardValue `json:"values"`
	// Withheld are the fields that hold a literal that the page masks in the code, at any depth: their value is not sent.
	Withheld []string `json:"withheld"`
	// Kept are the fields the form does not show, which a change leaves as they are: $import, $depends_on and the like.
	Kept []string   `json:"kept"`
	Form *BoardType `json:"form,omitempty"`
	// Reason says why the pen cannot change it, when it cannot.
	Reason string `json:"reason,omitempty"`
}

// BoardEdit is a change to a resource of the specification: fields set or unset, or the resource removed.
type BoardEdit struct {
	Addr   string                `json:"addr"`
	Set    map[string]BoardValue `json:"set,omitempty"`
	Unset  []string              `json:"unset,omitempty"`
	Remove bool                  `json:"remove,omitempty"`
	// Base is the digest of the file the change was read from: a file that changed since is not written over.
	Base string `json:"base"`
}

// BoardFileChange is one file of the project as a change makes it: its new text and the lines it differs in.
type BoardFileChange struct {
	File string `json:"file"`
	// Base is the digest of the file as the change was made from it; empty for a file the change writes new.
	Base string `json:"base"`
	New  bool   `json:"new,omitempty"`
	Text string `json:"text"`
	// Lines are, for each resource changed in it, the first and last line of the resource in the new text (0 when removed).
	Lines map[string][2]int `json:"lines"`
	// Diff is the change as lines, with three lines of context around each change.
	Diff []BoardDiffLine `json:"diff"`
	// old is the text the change was made from, which boardShown masks again to show the change.
	old string
}

// BoardDiffLine is a line of a change: Op is " " kept, "-" taken out, "+" put in, or "…" for lines that are left out.
// Line is its number in the new text, or in the old one for a line taken out.
type BoardDiffLine struct {
	Op   string `json:"op"`
	Line int    `json:"line,omitempty"`
	Text string `json:"text,omitempty"`
}

const maxBoardEdits = 32

// penTarget is where a resource is written: one field of one file of the project, whose value has one struct literal.
type penTarget struct {
	abs, name string
	src       []byte
	field     *ast.Field
	body      *ast.StructLit
	// scope are the labels of the structs around the resource, its own included: a reference that starts with one of
	// them would read it, and not the resource of the top level that the wire means.
	scope map[string]bool
	// kind is the kind of the board; typ and provKey the type and the provider of a kind of the schema.
	kind, typ, provKey string
	path               []string
}

// penDigest names the bytes of a file.
func penDigest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:12])
}

// penFiles are the files of the package of the project that the pen may change: .cue files directly in the project
// directory, regular, not links.
func (s *Server) penFiles(m *model) []string {
	dir, err := filepath.Abs(s.opts.Dir)
	if err != nil || m.spec.root == nil {
		return nil
	}
	var out []string
	for _, f := range m.spec.root.Sources {
		if filepath.Dir(f) != dir || !strings.HasSuffix(f, ".cue") {
			continue
		}
		if fi, err := os.Lstat(f); err != nil || !fi.Mode().IsRegular() {
			continue
		}
		out = append(out, f)
	}
	sort.Strings(out)
	return out
}

// penFind finds where the thing at addr is written. reason says why it cannot be changed here, when it cannot.
func (s *Server) penFind(m *model, addr string) (*penTarget, string) {
	if m.spec.root == nil {
		return nil, "The specification does not load."
	}
	var at cue.Path
	kind, typ, provKey := "", "", ""
	if res := m.spec.byPath[addr]; res != nil {
		at, kind, typ, provKey = res.Path, boardKindOfNode(res.Mode, res.Type), res.Type, res.ProviderKey
	} else {
		for _, o := range m.spec.root.Outputs {
			if o.Name == addr {
				at, kind = o.Path, "output"
			}
		}
		if kind == "" {
			return nil, "The specification has no node " + strconv.Quote(clip(addr, 80)) + "."
		}
	}
	if kind == "" {
		return nil, "A function call or a discovery is edited in the code."
	}
	var path []string
	for _, sel := range at.Selectors() {
		if sel.LabelType() != cue.StringLabel {
			return nil, "An element of a list: edit the list in the code."
		}
		path = append(path, sel.Unquoted())
	}
	var found []*penTarget
	for _, f := range s.penFiles(m) {
		src, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		file, err := parser.ParseFile(f, src, parser.ParseComments)
		if err != nil {
			continue
		}
		for _, t := range penSearch(file.Decls, path, map[string]bool{}) {
			t.abs, t.name, t.src, t.path = f, filepath.Base(f), src, path
			t.kind, t.typ, t.provKey = kind, typ, provKey
			found = append(found, t)
		}
	}
	switch {
	case len(found) == 0:
		return nil, "Not declared as a field of its own in a project file: a template, a loop or a condition produces it. Edit that code."
	case len(found) > 1:
		return nil, "Declared in " + strconv.Itoa(len(found)) + " places, which the board does not merge: edit it in the code."
	case found[0].body == nil:
		return nil, "The value is not a struct the board can add fields to: edit it in the code."
	}
	return found[0], ""
}

// penSearch finds the fields at path in a list of declarations, each with the struct literal its value holds. A field in
// a comprehension is not looked into: what it makes is not a field of the file.
func penSearch(decls []ast.Decl, path []string, scope map[string]bool) []*penTarget {
	here := map[string]bool{}
	for k := range scope {
		here[k] = true
	}
	var out []*penTarget
	for _, d := range decls {
		f, ok := d.(*ast.Field)
		if !ok {
			continue
		}
		name, _, err := ast.LabelName(f.Label)
		if err != nil || name != path[0] {
			continue
		}
		bodies := penBodies(f.Value)
		if len(path) == 1 {
			t := &penTarget{field: f, scope: here}
			if len(bodies) == 1 {
				t.body = bodies[0]
				for _, e := range t.body.Elts {
					if g, ok := e.(*ast.Field); ok {
						if l, _, err := ast.LabelName(g.Label); err == nil {
							t.scope[l] = true
						}
					}
				}
			}
			out = append(out, t)
			continue
		}
		for _, b := range bodies {
			inner := map[string]bool{}
			for k := range here {
				inner[k] = true
			}
			for _, e := range b.Elts {
				if g, ok := e.(*ast.Field); ok {
					if l, _, err := ast.LabelName(g.Label); err == nil {
						inner[l] = true
					}
				}
			}
			out = append(out, penSearch(b.Elts, path[1:], inner)...)
		}
	}
	return out
}

// penBodies are the struct literals of a value: the value itself, or the operands of a chain of &.
func penBodies(x ast.Expr) []*ast.StructLit {
	switch v := x.(type) {
	case *ast.StructLit:
		return []*ast.StructLit{v}
	case *ast.BinaryExpr:
		if v.Op == token.AND {
			return append(penBodies(v.X), penBodies(v.Y)...)
		}
	case *ast.ParenExpr:
		return penBodies(v.X)
	}
	return nil
}

// boardEditHandler answers GET /api/board/edit?addr=ADDR.
func (s *Server) boardEditHandler(w http.ResponseWriter, r *http.Request, m *model) {
	addr := r.URL.Query().Get("addr")
	if addr == "" || len(addr) > 512 {
		writeError(w, http.StatusBadRequest, "addr is the address of a resource")
		return
	}
	writeJSON(w, http.StatusOK, s.boardEditable(m, addr))
}

// boardEditable reads a resource as the pen can change it.
func (s *Server) boardEditable(m *model, addr string) *BoardEditable {
	out := &BoardEditable{Version: APIVersion, Addr: addr, Values: map[string]BoardValue{}, Withheld: []string{}, Kept: []string{}}
	t, reason := s.penFind(m, addr)
	if t == nil {
		out.Reason = reason
		if res := m.spec.byPath[addr]; res != nil {
			out.Type = res.Type
		}
		return out
	}
	out.Kind, out.Type = t.kind, t.typ
	out.File, out.Line, out.Base = t.name, t.field.Pos().Line(), penDigest(t.src)
	form, prov, reason := s.penForm(m, t)
	if form == nil {
		out.Reason = reason
		return out
	}
	out.Form, out.Provider = form, prov
	known := map[string]BoardField{}
	for _, f := range out.Form.Fields {
		known[f.Name] = f
	}
	sens, secrets, repeats := s.sensitiveOf(m, t.kind, t.typ, t.provKey), m.literals(nil, addr), newSecretSet()
	if f, err := parser.ParseFile(t.name, t.src); err == nil {
		s.fileSecrets(m, f, repeats)
	}
	for _, e := range t.body.Elts {
		g, ok := e.(*ast.Field)
		if !ok {
			continue
		}
		name, _, err := ast.LabelName(g.Label)
		f, inForm := known[name]
		if err != nil || !inForm {
			if err == nil {
				out.Kept = append(out.Kept, name)
			}
			continue
		}
		if (f.Sensitive || f.WriteOnly) && penLiteral(g.Value) || len(penSecrets(g, sens, nil, secrets, repeats)) > 0 {
			out.Withheld = append(out.Withheld, name)
			continue
		}
		out.Values[name] = penValue(m, t.src, g.Value, t.scope)
	}
	return out
}

// resourceBlock is the schema of a resource, a data source or an ephemeral resource of the specification, as the
// provider that runs it has it; nil when the board has none.
func (s *Server) resourceBlock(m *model, res *config.Resource) *schema.Block {
	k, ok := schemaKindOfMode(res.Mode)
	if !ok {
		return nil
	}
	label := ""
	if p, ok := m.spec.root.ProviderPath(res.ProviderKey); ok {
		label = p.String()
	}
	_, block := s.boardSchema(m, label, k, res.Type)
	return block
}

// penForm is the form of the thing a target is, and the provider struct that runs it; reason says why there is none.
func (s *Server) penForm(m *model, t *penTarget) (form *BoardType, provider, reason string) {
	if b := boardBuiltinOf(t.kind); b != nil {
		return b.form(), "", ""
	}
	k, _ := schemaKindOf(t.kind)
	label := ""
	if p, ok := m.spec.root.ProviderPath(t.provKey); ok {
		label = p.String()
	}
	p, block := s.boardSchema(m, label, k, t.typ)
	if block == nil {
		return nil, "", "Schema of " + t.typ + " not cached: no form."
	}
	return s.boardForm(m, p, k, t.typ, block), p.Label, ""
}

// penLiteral says whether an expression holds a literal anywhere: a value typed into the code.
func penLiteral(x ast.Expr) bool {
	lit := false
	ast.Walk(x, func(n ast.Node) bool {
		if b, ok := n.(*ast.BasicLit); ok && b.Kind != token.NULL {
			lit = true
		}
		return !lit
	}, nil)
	return lit
}

// penValue is a value as written, as the form shows it: a plain string as a text, a reference to a resource, or a list
// of them, as wires, anything else as CUE.
func penValue(m *model, src []byte, x ast.Expr, scope map[string]bool) BoardValue {
	if b, ok := x.(*ast.BasicLit); ok && b.Kind == token.STRING && !strings.HasPrefix(b.Value, `"""`) && !strings.HasPrefix(b.Value, "#") {
		if s, err := literal.Unquote(b.Value); err == nil {
			return BoardValue{Text: &s}
		}
	}
	if r, ok := penWire(m, x, scope); ok {
		return BoardValue{Wire: &r}
	}
	if l, ok := x.(*ast.ListLit); ok && len(l.Elts) > 0 {
		var ws []BoardRef
		for _, e := range l.Elts {
			r, ok := penWire(m, e, scope)
			if !ok {
				ws = nil
				break
			}
			ws = append(ws, r)
		}
		if ws != nil {
			return BoardValue{Wires: ws}
		}
	}
	return BoardValue{Expr: string(src[x.Pos().Offset():x.End().Offset()])}
}

// penWire reads a reference to an attribute of a resource of the specification, such as network.id, as a wire.
func penWire(m *model, x ast.Expr, scope map[string]bool) (BoardRef, bool) {
	sel, ok := x.(*ast.SelectorExpr)
	if !ok {
		return BoardRef{}, false
	}
	read, _, err := ast.LabelName(sel.Sel)
	if err != nil || !boardReadOK.MatchString(read) {
		return BoardRef{}, false
	}
	var parts []string
	for e := sel.X; ; {
		switch v := e.(type) {
		case *ast.SelectorExpr:
			l, _, err := ast.LabelName(v.Sel)
			if err != nil {
				return BoardRef{}, false
			}
			parts = append([]string{l}, parts...)
			e = v.X
			continue
		case *ast.Ident:
			parts = append([]string{v.Name}, parts...)
		default:
			return BoardRef{}, false
		}
		break
	}
	to := strings.Join(parts, ".")
	if _, ok := m.spec.byPath[to]; !ok || scope[parts[0]] {
		return BoardRef{}, false
	}
	return BoardRef{To: to, Read: read}, true
}

// errOverlap is two changes of one file that touch the same bytes.
var errOverlap = errors.New("two changes touch the same lines")

// penSplice is one change to the bytes of a file: what is between Start and End becomes Text.
type penSplice struct {
	start, end int
	text       string
}

// boardEdits makes the changes of a drawing to the files of the project: the new text of each file it changes, and the
// new file of a fold, last, with what the fold makes. A problem is about the change of one resource, by its address.
func (s *Server) boardEdits(m *model, d *BoardDraft, labels map[string]bool, problems *drawProblems) ([]BoardFileChange, *BoardFolded) {
	if len(d.Edits) > maxBoardEdits {
		problems.add("", "", "A drawing changes at most "+strconv.Itoa(maxBoardEdits)+" resources.")
		return nil, nil
	}
	type fileWork struct {
		name    string
		src     []byte
		splices []penSplice
		addrs   []string
		paths   map[string][]string
		removed map[string]bool
	}
	work := map[string]*fileWork{}
	var fold *foldWork
	if d.Fold != nil {
		if fold = s.boardFold(m, d, labels, problems); fold == nil {
			return nil, nil
		}
		for abs, sp := range fold.splices {
			work[abs] = &fileWork{name: filepath.Base(abs), src: fold.srcs[abs], splices: sp, removed: map[string]bool{}, paths: map[string][]string{}}
		}
	}
	seen := map[string]bool{}
	for _, e := range d.Edits {
		if seen[e.Addr] {
			problems.add(e.Addr, "", "The drawing changes "+e.Addr+" twice.")
			continue
		}
		seen[e.Addr] = true
		if labels[e.Addr] {
			problems.add(e.Addr, "@label", "A thing drawn has the name of a resource that the drawing changes.")
			continue
		}
		t, reason := s.penFind(m, e.Addr)
		if t == nil {
			problems.add(e.Addr, "", reason)
			continue
		}
		if e.Base != penDigest(t.src) {
			problems.add(e.Addr, "@base", t.name+" changed since "+e.Addr+" was read: read it again.")
			continue
		}
		fw := work[t.abs]
		if fw == nil {
			fw = &fileWork{name: t.name, src: t.src, removed: map[string]bool{}, paths: map[string][]string{}}
			work[t.abs] = fw
		} else {
			if penDigest(fw.src) != penDigest(t.src) {
				problems.add(e.Addr, "@base", t.name+" changed while it was read: read it again.")
				continue
			}
			t.src = fw.src
		}
		sp, ok := s.penSplices(m, t, e, labels, problems)
		if !ok {
			continue
		}
		fw.splices = append(fw.splices, sp...)
		fw.addrs = append(fw.addrs, e.Addr)
		fw.paths[e.Addr] = t.path
		fw.removed[e.Addr] = e.Remove
	}
	var out []BoardFileChange
	for _, fw := range work {
		text, err := penApply(fw.src, fw.splices)
		if err == nil {
			text = penPruneImports(string(fw.src), text)
		}
		if err != nil {
			about := "@fold"
			if len(fw.addrs) > 0 {
				about = fw.addrs[0]
			}
			problems.add(about, "", "The change of "+fw.name+" does not make CUE: "+clip(err.Error(), 200))
			continue
		}
		fc := BoardFileChange{File: fw.name, Base: penDigest(fw.src), Text: text, Lines: map[string][2]int{}, Diff: penDiff(string(fw.src), text), old: string(fw.src)}
		if f, err := parser.ParseFile(fw.name, text); err == nil {
			for _, a := range fw.addrs {
				if fw.removed[a] {
					fc.Lines[a] = [2]int{}
					continue
				}
				if hits := penSearch(f.Decls, fw.paths[a], nil); len(hits) == 1 {
					fc.Lines[a] = [2]int{hits[0].field.Pos().Line(), hits[0].field.End().Line()}
				}
			}
		}
		out = append(out, fc)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].File < out[j].File })
	if fold == nil {
		return out, nil
	}
	return append(out, fold.file), fold.folded
}

// penSplices are the changes to the bytes of one file that one edit makes.
func (s *Server) penSplices(m *model, t *penTarget, e BoardEdit, labels map[string]bool, problems *drawProblems) ([]penSplice, bool) {
	if e.Remove {
		if len(e.Set) > 0 || len(e.Unset) > 0 {
			problems.add(e.Addr, "", "A resource that is removed has no fields to set.")
			return nil, false
		}
		start, end, ok := penLines(t.src, penStart(t.field), t.field.End().Offset())
		if !ok {
			problems.add(e.Addr, "", "Shares its lines with other code: delete it in the code.")
			return nil, false
		}
		return []penSplice{{start: start, end: end}}, true
	}
	form, _, reason := s.penForm(m, t)
	if form == nil {
		problems.add(e.Addr, "", reason)
		return nil, false
	}
	known := map[string]BoardField{}
	for _, f := range form.Fields {
		known[f.Name] = f
	}
	written := map[string]*ast.Field{}
	for _, el := range t.body.Elts {
		if g, ok := el.(*ast.Field); ok {
			if name, _, err := ast.LabelName(g.Label); err == nil {
				written[name] = g
			}
		}
	}
	oneLine := t.body.Lbrace.IsValid() && t.body.Lbrace.Line() == t.body.Rbrace.Line()
	set, names, ok := penSets(m, t, e, known, labels, problems)
	if !ok {
		return nil, false
	}
	unset := map[string]bool{}
	for _, name := range e.Unset {
		unset[name] = true
	}
	if oneLine || !t.body.Lbrace.IsValid() {
		return penRewriteStruct(t, written, set, unset, e.Addr, problems)
	}
	var out []penSplice
	for name, expr := range set {
		if g := written[name]; g != nil {
			out = append(out, penSplice{start: g.Value.Pos().Offset(), end: g.Value.End().Offset(), text: expr})
		}
	}
	for name := range unset {
		g := written[name]
		if g == nil {
			continue
		}
		start, end, ok := penLines(t.src, penStart(g), g.End().Offset())
		if !ok {
			problems.add(e.Addr, name, "Shares its line with other code: unset it in the code.")
			return nil, false
		}
		out = append(out, penSplice{start: start, end: end})
	}
	var added []string
	for _, name := range names {
		if written[name] == nil {
			if _, isSet := set[name]; isSet {
				added = append(added, cueLabel(name)+": "+set[name])
			}
		}
	}
	if len(added) > 0 {
		at, indent := penInsertAt(t)
		var b strings.Builder
		for _, a := range added {
			b.WriteString(indent + strings.ReplaceAll(a, "\n", "\n"+indent) + "\n")
		}
		out = append(out, penSplice{start: at, end: at, text: b.String()})
	}
	return out, true
}

// penSets are the values of the fields an edit sets, as CUE, and the names of those fields in order. ok is false when
// one of them cannot be written, or a field is set and unset at once.
func penSets(m *model, t *penTarget, e BoardEdit, known map[string]BoardField, labels map[string]bool, problems *drawProblems) (map[string]string, []string, bool) {
	ok := true
	set := map[string]string{}
	names := make([]string, 0, len(e.Set))
	for name := range e.Set {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		f, isField := known[name]
		if !isField {
			problems.add(e.Addr, name, "There is no field "+strconv.Quote(clip(name, 60))+" to set.")
			ok = false
			continue
		}
		expr, heads, msg := boardExpr(e.Set[name], f, e.Addr, labels, m)
		// A wire means a resource of the top level, which a field around it would hide. CUE that is typed goes in as it
		// was written, and reads what CUE says it reads there.
		if v := e.Set[name]; msg == "" && (v.Wire != nil || len(v.Wires) > 0) {
			for h := range heads {
				if _, adds := e.Set[h]; t.scope[h] || adds {
					msg = "Here " + h + " names a field around the resource, which the wire would read instead: write the reference as CUE."
				}
			}
		}
		if msg != "" {
			problems.add(e.Addr, name, msg)
			ok = false
			continue
		}
		set[name] = expr
	}
	for _, name := range e.Unset {
		if _, isSet := e.Set[name]; isSet {
			problems.add(e.Addr, name, "A field is set or unset, not both.")
			ok = false
		}
	}
	return set, names, ok
}

// penRewriteStruct writes a struct that is on one line again, with the fields it keeps as they were written and the ones
// it gets: a field added to {a: 1} goes inside the braces.
func penRewriteStruct(t *penTarget, written map[string]*ast.Field, set map[string]string, unset map[string]bool, addr string, problems *drawProblems) ([]penSplice, bool) {
	if !t.body.Lbrace.IsValid() {
		problems.add(addr, "", "The struct has no braces: edit it in the code.")
		return nil, false
	}
	var parts []string
	done := map[string]bool{}
	for _, el := range t.body.Elts {
		g, ok := el.(*ast.Field)
		if !ok {
			parts = append(parts, string(t.src[el.Pos().Offset():el.End().Offset()]))
			continue
		}
		name, _, _ := ast.LabelName(g.Label)
		switch {
		case unset[name]:
		case set[name] != "":
			parts = append(parts, string(t.src[g.Pos().Offset():g.Value.Pos().Offset()])+set[name])
			done[name] = true
		default:
			parts = append(parts, string(t.src[g.Pos().Offset():g.End().Offset()]))
		}
	}
	names := make([]string, 0, len(set))
	for name := range set {
		if !done[name] {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		parts = append(parts, cueLabel(name)+": "+set[name])
	}
	text := "{" + strings.Join(parts, ", ") + "}"
	if strings.Contains(text, "\n") || len(text) > 100 {
		indent := penIndent(t.src, t.field.Pos().Offset())
		var b strings.Builder
		b.WriteString("{\n")
		for _, p := range parts {
			b.WriteString(indent + "\t" + strings.ReplaceAll(p, "\n", "\n"+indent+"\t") + "\n")
		}
		b.WriteString(indent + "}")
		text = b.String()
	}
	return []penSplice{{start: t.body.Lbrace.Offset(), end: t.body.Rbrace.Offset() + 1, text: text}}, true
}

// penStart is where a field begins, with the comments written above it.
func penStart(f *ast.Field) int {
	start := f.Pos().Offset()
	for _, cg := range ast.Comments(f) {
		if cg.Position == 0 && cg.Pos().IsValid() && cg.Pos().Offset() < start {
			start = cg.Pos().Offset()
		}
	}
	return start
}

// penLines widens [start, end) to whole lines, with the line break that ends them. ok is false when the lines hold other
// code than that; a comment at the end of the last line goes with it.
func penLines(src []byte, start, end int) (int, int, bool) {
	ls := bytes.LastIndexByte(src[:start], '\n') + 1
	if strings.TrimSpace(string(src[ls:start])) != "" {
		return 0, 0, false
	}
	le := bytes.IndexByte(src[end:], '\n')
	if le < 0 {
		le = len(src)
	} else {
		le += end + 1
	}
	rest := strings.TrimSpace(string(src[end:le]))
	rest = strings.TrimPrefix(rest, ",")
	if rest = strings.TrimSpace(rest); rest != "" && !strings.HasPrefix(rest, "//") {
		return 0, 0, false
	}
	return ls, le, true
}

// penInsertAt is where a new field of a struct written on several lines goes, before its closing brace, and the indent
// of its fields.
func penInsertAt(t *penTarget) (int, string) {
	at := bytes.LastIndexByte(t.src[:t.body.Rbrace.Offset()], '\n') + 1
	for _, el := range t.body.Elts {
		return at, penIndent(t.src, el.Pos().Offset())
	}
	return at, penIndent(t.src, t.body.Rbrace.Offset()) + "\t"
}

// penIndent is the white space that begins the line of an offset.
func penIndent(src []byte, off int) string {
	ls := bytes.LastIndexByte(src[:off], '\n') + 1
	i := ls
	for i < off && (src[i] == ' ' || src[i] == '\t') {
		i++
	}
	return string(src[ls:i])
}

// penPruneImports takes out of the new text of a file the imports that the change left unused, which CUE refuses: an
// import that the old text read and the new one does not. One that was unused before is left as it was.
func penPruneImports(old, text string) string {
	of, err := parser.ParseFile("old.cue", old)
	if err != nil {
		return text
	}
	nf, err := parser.ParseFile("new.cue", text)
	if err != nil {
		return text
	}
	before, after := penIdents(of), penIdents(nf)
	src := []byte(text)
	var splices []penSplice
	cut := func(n ast.Node) {
		if start, end, ok := penLines(src, n.Pos().Offset(), n.End().Offset()); ok {
			splices = append(splices, penSplice{start: start, end: end})
		}
	}
	for _, d := range nf.Decls {
		id, ok := d.(*ast.ImportDecl)
		if !ok {
			continue
		}
		var gone []*ast.ImportSpec
		for _, sp := range id.Specs {
			if name := penImportName(sp); before[name] && !after[name] {
				gone = append(gone, sp)
			}
		}
		if len(gone) > 0 && len(gone) == len(id.Specs) {
			cut(id)
			continue
		}
		for _, sp := range gone {
			cut(sp)
		}
	}
	if len(splices) == 0 {
		return text
	}
	if out, err := penApply(src, splices); err == nil {
		return out
	}
	return text
}

// penIdents are the identifiers a file refers to, outside its imports.
func penIdents(f *ast.File) map[string]bool {
	out := map[string]bool{}
	for _, d := range f.Decls {
		if _, ok := d.(*ast.ImportDecl); ok {
			continue
		}
		ast.Walk(d, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok {
				out[id.Name] = true
			}
			return true
		}, nil)
	}
	return out
}

// penImportName is the name a file refers to an import by: its own name, else the package the path names.
func penImportName(sp *ast.ImportSpec) string {
	if sp.Name != nil {
		return sp.Name.Name
	}
	path, err := strconv.Unquote(sp.Path.Value)
	if err != nil {
		return ""
	}
	if _, pkg, ok := strings.Cut(path, ":"); ok {
		return pkg
	}
	path, _, _ = strings.Cut(path, "@")
	return path[strings.LastIndex(path, "/")+1:]
}

// penApply makes the splices, from the last to the first, and formats the result when the file was formatted before, so
// that the fields of a changed struct line up again and the rest stays as it was.
func penApply(src []byte, splices []penSplice) (string, error) {
	sort.Slice(splices, func(i, j int) bool {
		if splices[i].start != splices[j].start {
			return splices[i].start > splices[j].start
		}
		return splices[i].end > splices[j].end
	})
	out := append([]byte(nil), src...)
	last := len(src) + 1
	for _, sp := range splices {
		if sp.end > last || sp.start > sp.end {
			return "", errOverlap
		}
		out = append(out[:sp.start], append([]byte(sp.text), out[sp.end:]...)...)
		last = sp.start
	}
	if _, err := parser.ParseFile("changed.cue", out); err != nil {
		return "", err
	}
	if was, err := format.Source(src); err == nil && bytes.Equal(was, src) {
		if f, err := format.Source(out); err == nil {
			out = f
		}
	}
	return string(out), nil
}

// penDiff is the change from one text to another as lines, with three lines of context around each change. It compares
// line by line after the common head and tail, which is what a change of the pen makes: one run of changed lines a struct.
func penDiff(a, b string) []BoardDiffLine {
	ops := lcsDiff(strings.Split(a, "\n"), strings.Split(b, "\n"))
	keep := make([]bool, len(ops))
	for i, op := range ops {
		if op[0] != ' ' {
			for j := max(0, i-3); j <= min(len(ops)-1, i+3); j++ {
				keep[j] = true
			}
		}
	}
	var out []BoardDiffLine
	gap := false
	was, now := 0, 0
	for i, op := range ops {
		l := BoardDiffLine{Op: op[:1], Text: op[1:]}
		switch l.Op {
		case "-":
			was++
			l.Line = was
		case "+":
			now++
			l.Line = now
		default:
			was++
			now++
			l.Line = now
		}
		if !keep[i] {
			gap = true
			continue
		}
		if gap && len(out) > 0 {
			out = append(out, BoardDiffLine{Op: "…"})
		}
		gap = false
		out = append(out, l)
	}
	if len(out) > 400 {
		out = append(out[:400], BoardDiffLine{Op: "…"})
	}
	return out
}

// lcsDiff is the diff of two lists of lines by their longest common subsequence, after the lines they share at the head
// and the tail. A middle of more than 2,000 lines on a side is shown as all taken out and all put in.
func lcsDiff(a, b []string) []string {
	head := 0
	for head < len(a) && head < len(b) && a[head] == b[head] {
		head++
	}
	tail := 0
	for tail < len(a)-head && tail < len(b)-head && a[len(a)-1-tail] == b[len(b)-1-tail] {
		tail++
	}
	var out []string
	for _, l := range a[:head] {
		out = append(out, " "+l)
	}
	ma, mb := a[head:len(a)-tail], b[head:len(b)-tail]
	if len(ma) > 2000 || len(mb) > 2000 {
		for _, l := range ma {
			out = append(out, "-"+l)
		}
		for _, l := range mb {
			out = append(out, "+"+l)
		}
	} else {
		n, k := len(ma), len(mb)
		dp := make([][]int, n+1)
		for i := range dp {
			dp[i] = make([]int, k+1)
		}
		for i := n - 1; i >= 0; i-- {
			for j := k - 1; j >= 0; j-- {
				if ma[i] == mb[j] {
					dp[i][j] = dp[i+1][j+1] + 1
				} else {
					dp[i][j] = max(dp[i+1][j], dp[i][j+1])
				}
			}
		}
		i, j := 0, 0
		for i < n || j < k {
			switch {
			case i < n && j < k && ma[i] == mb[j]:
				out = append(out, " "+ma[i])
				i++
				j++
			case i < n && (j == k || dp[i+1][j] >= dp[i][j+1]):
				out = append(out, "-"+ma[i])
				i++
			default:
				out = append(out, "+"+mb[j])
				j++
			}
		}
	}
	for _, l := range a[len(a)-tail:] {
		out = append(out, " "+l)
	}
	return out
}

// penRead reads a file the pen may change: a regular file, not a link.
func penRead(path string) ([]byte, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, errors.New(filepath.Base(path) + " is not a regular file")
	}
	return os.ReadFile(path)
}

// penReplace writes the new text of a file of the project: into a file beside it, then renamed over it, so a reader
// sees the old text or the new and never a part. The file keeps its mode.
func penReplace(path, text string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".board-*")
	if err != nil {
		return err
	}
	_, werr := tmp.WriteString(text)
	if werr == nil {
		werr = tmp.Chmod(fi.Mode().Perm())
	}
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(tmp.Name(), path)
	}
	if werr != nil {
		_ = os.Remove(tmp.Name())
	}
	return werr
}

// boardShown is a check as the page may see it: the files it changes with every value that a sensitive attribute is
// given as a literal masked, as the source of a node is, and every sensitive value of the state. The check that saves and
// plans keeps the text as it is.
func (s *Server) boardShown(m *model, chk *BoardCheck) *BoardCheck {
	if len(chk.Files) == 0 {
		return chk
	}
	out := *chk
	out.Files = make([]BoardFileChange, len(chk.Files))
	for i, fc := range chk.Files {
		old := s.penMasked(m, fc.old)
		fc.Text = s.penMasked(m, fc.Text)
		fc.Diff = penDiff(old, fc.Text)
		out.Files[i] = fc
	}
	return &out
}

// sensitiveOf are the names, at any depth, of what the schema of a type says is sensitive; empty when the board has no
// schema of it. provKey is the key of the provider in the specification.
func (s *Server) sensitiveOf(m *model, kind, typ, provKey string) map[string]bool {
	k, ok := schemaKindOf(kind)
	if !ok || typ == "" {
		return nil
	}
	label := ""
	if p, ok := m.spec.root.ProviderPath(provKey); ok {
		label = p.String()
	}
	return s.sensitiveNames(m, label, k, typ)
}

func (s *Server) sensitiveNames(m *model, label string, k boardSchemaKind, typ string) map[string]bool {
	if _, block := s.boardSchema(m, label, k, typ); block != nil {
		return sensitivity.SensitiveNames(block)
	}
	return nil
}

// penSecrets are the string literals below n that the page masks: those given to a field that is sensitive by its schema
// or by its name, at any depth, and those that hold one of the known secrets. What a sensitive field is given is added to
// repeats, when there is one.
func penSecrets(n ast.Node, sens map[string]bool, repeats *secretSet, known ...*secretSet) []ast.Node {
	var out []ast.Node
	under := func(x ast.Node) {
		ast.Walk(x, func(c ast.Node) bool {
			switch l := c.(type) {
			case *ast.BasicLit:
				if l.Kind == token.STRING {
					out = append(out, l)
					if v, err := literal.Unquote(l.Value); err == nil && repeats != nil {
						repeats.add(v)
					}
				}
				return false
			case *ast.Interpolation:
				out = append(out, l)
				return false
			}
			return true
		}, nil)
	}
	ast.Walk(n, func(c ast.Node) bool {
		switch x := c.(type) {
		case *ast.Field:
			if name, _, err := ast.LabelName(x.Label); err == nil && (sens[name] || guarded(name)) {
				under(x.Value)
				return false
			}
		case *ast.BasicLit:
			if v, err := literal.Unquote(x.Value); x.Kind == token.STRING && err == nil && slices.ContainsFunc(known, func(k *secretSet) bool { return k.leaks(v) }) {
				out = append(out, x)
			}
		}
		return true
	}, nil)
	return out
}

// fileSecrets are the string literals of a file that a sensitive attribute of a resource is given, or a field beside the
// resources whose name says that it is a secret. Their values are added to repeats.
func (s *Server) fileSecrets(m *model, f *ast.File, repeats *secretSet) []ast.Node {
	var out []ast.Node
	ast.Walk(f, func(n ast.Node) bool {
		g, ok := n.(*ast.Field)
		if !ok {
			return true
		}
		label, k, typ := penResourceType(g.Value)
		if typ == "" {
			// a struct is walked into: the name of a group or of a resource is not that of a value
			if name, _, err := ast.LabelName(g.Label); err == nil && guarded(name) && len(penBodies(g.Value)) == 0 {
				out = append(out, penSecrets(g, nil, repeats)...)
			}
			return true
		}
		sens := s.sensitiveNames(m, label, k, typ)
		for _, body := range penBodies(g.Value) {
			out = append(out, penSecrets(body, sens, repeats)...)
		}
		return true
	}, nil)
	return out
}

// penMasked is the text of a file with the string literals that a sensitive attribute of a resource is given masked, at any
// depth, as the source of a node has them; those of a field beside the resources whose name says that it is a secret; their
// repeats in the file; and every sensitive value of the state. A resource is known by its type, $P.#Resource.T, so
// one in a definition is masked as one at the top.
func (s *Server) penMasked(m *model, text string) string {
	if text == "" {
		return text
	}
	f, err := parser.ParseFile("shown.cue", text, parser.ParseComments)
	if err != nil {
		return m.scrubText(text)
	}
	type span struct{ from, to int }
	var spans []span
	add := func(n ast.Node) { spans = append(spans, span{n.Pos().Offset(), n.End().Offset()}) }
	repeats := newSecretSet()
	for _, l := range s.fileSecrets(m, f, repeats) {
		add(l)
	}
	if len(repeats.list) > 0 {
		ast.Walk(f, func(n ast.Node) bool {
			if l, ok := n.(*ast.BasicLit); ok && l.Kind == token.STRING {
				if v, err := literal.Unquote(l.Value); err == nil && repeats.leaks(v) {
					add(l)
				}
			}
			return true
		}, nil)
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].from < spans[j].from })
	var b strings.Builder
	pos := 0
	for _, sp := range spans {
		if sp.from < pos || sp.to > len(text) || sp.from < 0 {
			continue
		}
		b.WriteString(text[pos:sp.from] + `"` + mask + `"`)
		// a literal on several lines keeps its lines, so that the lines of the change keep their numbers
		b.WriteString(strings.Repeat("\n"+mask, strings.Count(text[sp.from:sp.to], "\n")))
		pos = sp.to
	}
	b.WriteString(text[pos:])
	return m.scrubText(b.String())
}

// penResourceType reads the provider label, the schema kind and the type of a resource, a data source or an ephemeral
// resource from the code of its value: an operand $P.#Resource.T (or #Data, #Ephemeral) of a chain of &.
func penResourceType(x ast.Expr) (label string, k boardSchemaKind, typ string) {
	for {
		b, ok := x.(*ast.BinaryExpr)
		if !ok || b.Op != token.AND {
			break
		}
		if l, kk, t := penResourceType(b.Y); t != "" {
			return l, kk, t
		}
		x = b.X
	}
	sel, ok := x.(*ast.SelectorExpr)
	if !ok {
		return "", k, ""
	}
	typ, _, _ = ast.LabelName(sel.Sel)
	mid, ok := sel.X.(*ast.SelectorExpr)
	if !ok {
		return "", k, ""
	}
	member, _, _ := ast.LabelName(mid.Sel)
	k, known := schemaKindOfMode(member)
	if !known {
		return "", k, ""
	}
	id, ok := mid.X.(*ast.Ident)
	if !ok {
		return "", k, ""
	}
	return id.Name, k, typ
}
