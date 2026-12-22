package convert

import (
	"math/big"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/ast"
	"cuelang.org/go/cue/token"
	"github.com/cockroachdb/apd/v3"
)

// PathFill is a value to unify into a configuration at Path.
type PathFill struct {
	Path  cue.Path
	Value any
	// Rank is the place of the fill among the fields of the specification: FillAll
	// writes the fills with a lower rank first, and those of one rank in the order
	// it is given them.
	Rank int
}

// FillAll unifies every fill into v with one evaluation of v. Filling one path
// at a time evaluates the whole configuration again for each fill, which makes
// the cost of n fills grow with n times the size of the configuration.
//
// The fills are written as one struct literal, which is unified with v once.
// Each fill as a value of its own would be a conjunct of every struct above it,
// and CUE checks each field of a closed struct against each of them, so the one
// evaluation cost many times more for thousands of fills than for one. The
// fields of the literal are in the order of the fills (PathFill.Rank): CUE keeps
// the order in which a struct declares its fields, so the caller gives the fills
// the order of the specification.
//
// A fill that a literal cannot hold (its path has an index, a definition or a
// hidden field in it, or its value is of a type that ToGo does not make) is
// unified as a value.
func FillAll(v cue.Value, fills []PathFill) cue.Value {
	if len(fills) == 0 {
		return v
	}
	byRank := func(a, b PathFill) int { return a.Rank - b.Rank }
	if !slices.IsSortedFunc(fills, byRank) {
		fills = slices.Clone(fills)
		slices.SortStableFunc(fills, byRank)
	}
	root := &fillNode{}
	var others []cue.Value
	var empty cue.Value
	for _, f := range fills {
		if !root.add(f) {
			if !empty.Exists() {
				empty = v.Context().CompileString("{}")
			}
			others = append(others, empty.FillPath(f.Path, f.Value))
		}
	}
	if len(root.children) > 0 {
		v = v.Unify(v.Context().BuildExpr(root.literal()))
	}
	if len(others) > 0 {
		v = v.Unify(unifyAll(others))
	}
	return v
}

// Refused is a fill that a configuration does not hold.
type Refused struct {
	// Index is the place of the fill in the fills that were given.
	Index int
	Err   error
}

// FillHolding unifies the fills into v that hold: a fill that conflicts with v,
// or with v and the fills before it that hold, is left out. kept is unified as
// well and is known to hold. It returns the value, everything that is unified in
// it, and the fills that were left out.
//
// The fills are tried together, and in halves when they do not hold together, so
// one conflict among n fills takes about twice the logarithm of n evaluations
// and not n.
func FillHolding(v cue.Value, kept, fills []PathFill) (cue.Value, []PathFill, []Refused) {
	kept = slices.Clone(kept)
	var out cue.Value
	var refused []Refused
	var try func(from, to int)
	try = func(from, to int) {
		all := slices.Concat(kept, fills[from:to])
		next := FillAll(v, all)
		err := next.Validate()
		switch {
		case err == nil:
			out, kept = next, all
		case to-from == 1:
			refused = append(refused, Refused{Index: from, Err: err})
		default:
			mid := from + (to-from)/2
			try(from, mid)
			try(mid, to)
		}
	}
	if len(fills) > 0 {
		try(0, len(fills))
	}
	if !out.Exists() {
		out = FillAll(v, kept)
	}
	return out, kept, refused
}

func unifyAll(vals []cue.Value) cue.Value {
	if len(vals) == 1 {
		return vals[0]
	}
	mid := len(vals) / 2
	return unifyAll(vals[:mid]).Unify(unifyAll(vals[mid:]))
}

// fillNode is a struct on the way to the fills below it.
type fillNode struct {
	name     string
	children []*fillNode
	index    map[string]*fillNode
	// values holds the fills of the path itself. Two fills of one path are two
	// fields of the same name, which CUE unifies.
	values []ast.Expr
}

// add puts a fill into the tree. It reports false, and changes nothing, for a
// fill that a literal cannot hold.
func (n *fillNode) add(f PathFill) bool {
	sels := f.Path.Selectors()
	if f.Path.Err() != nil || len(sels) == 0 {
		return false
	}
	for _, s := range sels {
		if s.Type() != cue.StringLabel {
			return false
		}
	}
	x, ok := goLiteral(f.Value)
	if !ok {
		return false
	}
	for _, s := range sels {
		n = n.child(s.Unquoted())
	}
	n.values = append(n.values, x)
	return true
}

func (n *fillNode) child(name string) *fillNode {
	if c, ok := n.index[name]; ok {
		return c
	}
	if n.index == nil {
		n.index = map[string]*fillNode{}
	}
	c := &fillNode{name: name}
	n.index[name] = c
	n.children = append(n.children, c)
	return c
}

func (n *fillNode) literal() *ast.StructLit {
	st := &ast.StructLit{}
	for _, c := range n.children {
		for _, x := range c.values {
			st.Elts = append(st.Elts, literalField(c.name, x))
		}
		if len(c.children) > 0 {
			st.Elts = append(st.Elts, literalField(c.name, c.literal()))
		}
	}
	return st
}

func literalField(name string, x ast.Expr) *ast.Field {
	return &ast.Field{Label: ast.NewString(name), Value: x}
}

// goLiteral writes a value that ToGo makes as the CUE literal that FillPath
// would make of it: nil leaves the field open (_), and the keys of a map are
// sorted. ok is false for a value of any other type.
func goLiteral(x any) (e ast.Expr, ok bool) {
	switch x := x.(type) {
	case nil:
		return ast.NewIdent("_"), true
	case string:
		return ast.NewString(strings.ToValidUTF8(x, string(utf8.RuneError))), true
	case bool:
		return ast.NewBool(x), true
	case int:
		return numberLiteral(token.INT, strconv.Itoa(x)), true
	case int64:
		return numberLiteral(token.INT, strconv.FormatInt(x, 10)), true
	case *big.Int:
		if x == nil {
			return nil, false
		}
		return numberLiteral(token.INT, x.String()), true
	case *apd.Decimal:
		if x == nil {
			return nil, false
		}
		return numberLiteral(token.FLOAT, x.Text('G')), true
	case []any:
		l := &ast.ListLit{}
		for _, v := range x {
			e, ok := goLiteral(v)
			if !ok {
				return nil, false
			}
			l.Elts = append(l.Elts, e)
		}
		return l, true
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		st := &ast.StructLit{}
		for _, k := range keys {
			e, ok := goLiteral(x[k])
			if !ok {
				return nil, false
			}
			st.Elts = append(st.Elts, literalField(k, e))
		}
		return st, true
	}
	return nil, false
}

func numberLiteral(kind token.Token, s string) ast.Expr {
	if abs, negative := strings.CutPrefix(s, "-"); negative {
		return &ast.UnaryExpr{Op: token.SUB, X: ast.NewLit(kind, abs)}
	}
	return ast.NewLit(kind, s)
}
