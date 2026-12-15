package engine

import (
	"strings"
	"testing"

	"github.com/pravo-systems/pravo/internal/protect"
	"github.com/pravo-systems/pravo/internal/state"
)

// A rule that sets approvals.hardware counts only the approvals of security keys that reported a
// touch, and says why one does not count.
func TestApprovalsFromSecurityKeysCountOnlyWhenTouched(t *testing.T) {
	appr := func(key string, hw, touched bool) Approval {
		return Approval{PlanVerdict: PlanVerdict{Status: protect.SigVerified, Signer: key, Key: key, Hardware: hw, Touched: touched}, Role: protect.RoleWriter}
	}
	soft, noTouch, good := appr("soft", false, false), appr("lazy", true, false), appr("ada", true, true)
	all := []Approval{soft, noTouch, good}

	plain := &ApprovalNeed{Min: 1, Role: protect.RoleWriter, Self: true}
	if got := plain.Counted(all, nil); len(got) != 3 {
		t.Fatalf("without the field %d approvals count, want 3", len(got))
	}
	hw := &ApprovalNeed{Min: 2, Role: protect.RoleWriter, Self: true, Hardware: true, By: []string{"keys@1"}}
	got := hw.Counted(all, nil)
	if len(got) != 1 || got[0].Signer != "ada" {
		t.Fatalf("counted %v, want only ada", got)
	}
	if _, met := hw.Standing(all, nil); met {
		t.Error("one touched security key met a need of two")
	}
	if w := hw.Why(soft, nil); !strings.Contains(w, "not one") {
		t.Errorf("software key: %q", w)
	}
	if w := hw.Why(noTouch, nil); !strings.Contains(w, "did not report a touch") {
		t.Errorf("untouched key: %q", w)
	}
	if w := hw.Why(good, nil); w != "" {
		t.Errorf("a touched key: %q", w)
	}
	if !strings.Contains(hw.Ask(), "security key") {
		t.Errorf("the ask does not say it: %q", hw.Ask())
	}
}

func TestARuleAsksForSecurityKeys(t *testing.T) {
	e := policyEngine()
	doc := e.Root.Ctx.CompileString("{}")
	need, err := approvalNeed(e, doc, []state.PolicyVersion{{Name: "keys", Seq: 1, Text: `approvals: {min: 1, hardware: true}`}, {Name: "plain", Seq: 1, Text: `approvals: {min: 1}`}})
	if err != nil || need == nil || !need.Hardware || need.Min != 1 {
		t.Fatalf("need %+v, %v", need, err)
	}
	need, err = approvalNeed(e, doc, []state.PolicyVersion{{Name: "plain", Seq: 1, Text: `approvals: {min: 1}`}})
	if err != nil || need == nil || need.Hardware {
		t.Fatalf("need %+v, %v", need, err)
	}
}
