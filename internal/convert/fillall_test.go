package convert

import (
	"fmt"
	"math/big"
	"strings"
	"testing"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"
	"github.com/cockroachdb/apd/v3"
)

func fillAt(path string, rank int, v any) PathFill {
	return PathFill{Path: cue.ParsePath(path), Value: v, Rank: rank}
}

// rendered lists every value below v with its path, in order.
func rendered(t *testing.T, v cue.Value) string {
	t.Helper()
	var b strings.Builder
	var walk func(v cue.Value)
	walk = func(v cue.Value) {
		fmt.Fprintf(&b, "%s %v", v.Path(), v.IncompleteKind())
		switch v.IncompleteKind() {
		case cue.StructKind:
			b.WriteByte('\n')
			it, err := v.Fields(cue.Hidden(true), cue.Definitions(true), cue.Optional(true))
			if err != nil {
				t.Fatal(err)
			}
			for it.Next() {
				walk(it.Value())
			}
		case cue.ListKind:
			b.WriteByte('\n')
			it, err := v.List()
			if err != nil {
				t.Fatal(err)
			}
			for it.Next() {
				walk(it.Value())
			}
		default:
			fmt.Fprintf(&b, " %v\n", v)
		}
	}
	walk(v)
	return b.String()
}

const fillSpec = `
#T: {id: string | null, n: number | null, on: bool | null, tags: {[string]: string} | null, list: [...] | null, name?: string}
a: #T
b: #T & {name: a.id}
"odd key": deep: #T
_hidden: id: string | null
all: [for k, v in {x: a, y: b} {"\(k)=\(v.id)"}]
`

// One literal of all the fills gives what filling one path after another gives.
func TestFillAllIsFillPathForEveryFill(t *testing.T) {
	huge, _ := new(big.Int).SetString("123456789012345678901234567890", 10)
	for name, fills := range map[string][]PathFill{
		"none":    nil,
		"scalars": {fillAt("a", 0, map[string]any{"id": "i-1", "n": int64(-3), "on": true}), fillAt("b", 1, map[string]any{"id": "i-2", "n": 7})},
		"nil":     {fillAt("a", 0, map[string]any{"id": "i-1", "tags": nil}), fillAt("b", 1, nil)},
		"nested": {fillAt("a", 0, map[string]any{"id": "x", "tags": map[string]any{"z": "1", "a b": "2"},
			"list": []any{"p", int64(1), map[string]any{"q": []any{}}}})},
		"big":         {fillAt("a", 0, map[string]any{"n": huge}), fillAt("b", 0, map[string]any{"n": new(big.Int).Neg(huge)})},
		"float":       {fillAt("a", 0, map[string]any{"n": big.NewFloat(0.5)}), fillAt("b", 1, map[string]any{"id": "after"})},
		"decimal":     {fillAt("a", 0, map[string]any{"n": apd.New(12345678901234567, -17)}), fillAt("b", 0, map[string]any{"n": apd.New(-1, -9)})},
		"quoted path": {fillAt(`"odd key".deep`, 0, map[string]any{"id": "k"})},
		"hidden path": {{Path: cue.MakePath(cue.Hid("_hidden", "_")), Value: map[string]any{"id": "h"}}, fillAt("a.id", 0, "i")},
		"same path":   {fillAt("a", 0, map[string]any{"id": "i-1"}), fillAt("a", 0, map[string]any{"n": 2}), fillAt("a.on", 0, false)},
		"text":        {fillAt("a.id", 0, "\\(b.id) \"q\"\n\x00 \u2028"), fillAt("b.id", 0, "bad \xff utf8")},
	} {
		t.Run(name, func(t *testing.T) {
			v := cuecontext.New().CompileString(fillSpec)
			if err := v.Err(); err != nil {
				t.Fatal(err)
			}
			want := v
			for _, f := range fills {
				want = want.FillPath(f.Path, f.Value)
			}
			got := FillAll(v, fills)
			if g, w := rendered(t, got), rendered(t, want); g != w {
				t.Errorf("FillAll gives\n%s\nand one fill at a time\n%s", g, w)
			}
		})
	}
}

// The fields that the fills are first to name are in the order of the
// specification, whatever the order in which their tasks ended.
func TestFillAllKeepsTheOrderOfTheSpecification(t *testing.T) {
	v := cuecontext.New().CompileString(`c: {[string]: {id: string}}, for k in ["z", "m", "a"] {c: (k): {}}, keys: [for k, _ in c {k}]`)
	got := FillAll(v, []PathFill{fillAt("c.a", 3, map[string]any{"id": "3"}), fillAt("c.z", 1, map[string]any{"id": "1"}), fillAt("c.m", 2, map[string]any{"id": "2"})})
	if s := fmt.Sprint(got.LookupPath(cue.ParsePath("keys"))); s != `["z", "m", "a"]` {
		t.Errorf("keys = %s", s)
	}
}

func TestFillHoldingLeavesOutWhatConflicts(t *testing.T) {
	var spec strings.Builder
	const n = 40
	for i := range n {
		fmt.Fprintf(&spec, "r%d: {id: string | null}\n", i)
	}
	spec.WriteString("bad: r7.id & \"never\"\nr31: id: =~\"^no\"\n")
	v := cuecontext.New().CompileString(spec.String())
	var fills []PathFill
	for i := range n {
		fills = append(fills, fillAt(fmt.Sprintf("r%d", i), i, map[string]any{"id": fmt.Sprintf("i-%d", i)}))
	}
	keep := []PathFill{fillAt("kept", 0, "k")}
	got, held, refused := FillHolding(v, keep, fills)
	if len(refused) != 2 || refused[0].Index != 7 || refused[1].Index != 31 {
		t.Fatalf("refused %+v, want 7 and 31", refused)
	}
	for _, r := range refused {
		if r.Err == nil {
			t.Errorf("%d is refused without a reason", r.Index)
		}
	}
	if len(held) != 1+n-2 || len(keep) != 1 {
		t.Errorf("%d fills are held, want %d", len(held), 1+n-2)
	}
	if err := got.Validate(); err != nil {
		t.Errorf("what is held does not validate: %v", err)
	}
	for i := range n {
		id, err := got.LookupPath(cue.ParsePath(fmt.Sprintf("r%d.id", i))).String()
		if left := i == 7 || i == 31; left == (err == nil) {
			t.Errorf("r%d.id = %q, %v", i, id, err)
		}
	}
	if s, err := got.LookupPath(cue.ParsePath("kept")).String(); err != nil || s != "k" {
		t.Errorf("kept = %q, %v", s, err)
	}

	// Of two fills that conflict with each other the first is held.
	two := []PathFill{fillAt("r1.id", 0, "first"), fillAt("r1.id", 0, "second")}
	if _, held, refused = FillHolding(v, nil, two); len(held) != 1 || len(refused) != 1 || refused[0].Index != 1 {
		t.Errorf("held %v, refused %v", held, refused)
	}
	// Nothing to fill is what was kept.
	if got, held, refused = FillHolding(v, keep, nil); len(held) != 1 || refused != nil || !got.LookupPath(cue.ParsePath("kept")).Exists() {
		t.Errorf("held %v, refused %v", held, refused)
	}
}
