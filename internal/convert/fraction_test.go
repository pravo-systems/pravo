package convert

import (
	"math/big"
	"testing"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// A number that a provider computes reaches the resource that reads it with every
// digit. CUE writes a big.Float with ten.
func TestAFractionKeepsItsDigits(t *testing.T) {
	const digits = "0.1234567890123456"
	parsed, _, err := big.ParseFloat("0.1", 10, 512, big.ToNearestEven)
	if err != nil {
		t.Fatal(err)
	}
	for want, f := range map[string]*big.Float{
		digits:                    big.NewFloat(0.1234567890123456),
		"-1234567.890123":         big.NewFloat(-1234567.890123),
		"1e-7":                    big.NewFloat(1e-7),
		"0.1":                     parsed,
		"2.2250738585072014e-308": big.NewFloat(2.2250738585072014e-308),
	} {
		g, err := ToGo(tftypes.NewValue(tftypes.Number, f))
		if err != nil {
			t.Fatal(err)
		}
		ctx := cuecontext.New()
		spec := ctx.CompileString("a: n: number | null\nb: a.n\nsame: b & " + want)
		for how, v := range map[string]cue.Value{
			"FillPath": spec.FillPath(cue.ParsePath("a.n"), g),
			"FillAll":  FillAll(spec, []PathFill{{Path: cue.ParsePath("a.n"), Value: g}}),
		} {
			if err := v.Validate(cue.Concrete(true)); err != nil {
				t.Errorf("%s of %s: %v", how, want, err)
			}
		}
	}
}

// The elements of a set are matched to those of the specification by number.
func TestASetElementMatchesItsFraction(t *testing.T) {
	for spec, want := range map[string]bool{"0.12345678901234567": true, "0.123456789": false, "12.345678901234567E-2": true, `"x"`: false} {
		v := cuecontext.New().CompileString(spec)
		if got := setElemMatches(v, tftypes.NewValue(tftypes.Number, big.NewFloat(0.12345678901234567))); got != want {
			t.Errorf("%s matches: %v, want %v", spec, got, want)
		}
	}
}
