package engine

import (
	"encoding/json"
	"math/big"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// A fraction is a number in the plan document, as an integer is: a policy compares it.
func TestThePlanDocumentHoldsAFractionAsANumber(t *testing.T) {
	for want, f := range map[string]*big.Float{"0.5": big.NewFloat(0.5), "0.1234567890123456": big.NewFloat(0.1234567890123456), "1E-7": big.NewFloat(1e-7), "3": big.NewFloat(3)} {
		b, err := json.Marshal(ToData(tftypes.NewValue(tftypes.Number, f)))
		if err != nil || string(b) != want {
			t.Errorf("%s, %v, want %s", b, err, want)
		}
	}
}
