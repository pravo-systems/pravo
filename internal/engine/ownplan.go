package engine

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/pravo-systems/pravo/internal/protect"
)

// A saved plan says more than what is to change. It holds what its author read of the
// objects, and the apply starts from that; it names the records to remove and to move and
// the objects behind them; and the policies judge the values it shows. An apply can check
// the revisions of the records and what the provider plans, and neither says that an object
// is the one the plan shows.
//
// With roles, a reader can store a plan and holds the key that seals one, and must not be
// able to change the state. So the word of a plan counts when a writer signed it. For any
// other plan the apply makes a plan of its own, from the same specification and state, and
// applies that one where the two agree. The saved plan chooses which changes are made, and
// nothing that is applied, recorded or judged is taken from it.

// OwnPlan returns the plan to apply for the saved plan pf: pf itself when a writer vouches
// for it or the state gives no roles, and otherwise a plan made now that makes the changes
// of pf. A change that this engine would not plan as pf shows it is ErrStalePlan.
func (e *Engine) OwnPlan(ctx context.Context, pf *PlanFile) (*PlanFile, error) {
	ok, err := e.signedByWriter(ctx, pf)
	if err != nil || ok {
		return pf, err
	}
	own, err := e.planAgain(ctx, pf)
	if err != nil {
		return nil, fmt.Errorf("no writer signed the saved plan, so it is checked against a plan made now, which failed: %w", err)
	}
	return e.agreed(pf, own)
}

// signedByWriter reports whether the plan can be taken at its word: a key that may write the
// state signed it, or the state does not tell the keys that may from the ones that may not.
func (e *Engine) signedByWriter(ctx context.Context, pf *PlanFile) (bool, error) {
	readers, _ := e.judgingReaders(ctx)
	if e.State.Sealer() == nil || !protect.RolesOn(readers) {
		return true, nil
	}
	writes := func(key string) bool {
		role, known := protect.RoleOf(readers, key)
		return known && role.Allows(protect.RoleWriter)
	}
	if e.planID == "" {
		s := pf.signature
		if s == nil || s.Signature == nil {
			return false, nil
		}
		status, _ := protect.VerifySignature(s.Signature, readers, protect.DomainPlan, e.State.Lineage(), planSigParts(pf.Digest, s.At, "")...)
		return status == protect.SigVerified && writes(s.Signature.Key), nil
	}
	storers, err := NewPlanStoreFor(e.State).Storers(ctx, e.planID, pf.Digest, readers)
	return slices.ContainsFunc(storers, writes), err
}

// planAgain plans the specification on the state as it is now, on a store whose writes stay
// in memory. It reads the objects that pf says it read, whatever their refresh age.
func (e *Engine) planAgain(ctx context.Context, pf *PlanFile) (*PlanFile, error) {
	st, err := e.State.Overlay(ctx)
	if err != nil {
		return nil, err
	}
	opts := e.Opts
	opts.Refresh, opts.Destroy, opts.Full, opts.Replace = RefreshAge, pf.Destroy, false, nil
	opts.Memo, opts.Reserve, opts.Judged, opts.Event = nil, 0, nil, nil
	opts.Progress = func(string, ...any) {}
	if pf.NoRefresh {
		opts.Refresh = RefreshNone
	}
	asked := map[string]bool{}
	for _, sc := range pf.Changes {
		if sc.Applied {
			continue
		}
		asked[sc.Addr] = sc.Refreshed
		if sc.Forced && sc.Mode == "managed" && e.State.Get(sc.Addr) != nil {
			opts.Replace = append(opts.Replace, sc.Addr)
		}
	}
	// The providers configure themselves from the engine that was made last.
	value, convert := e.Providers.ConfigValue, e.Providers.ConfigConvert
	defer func() { e.Providers.ConfigValue, e.Providers.ConfigConvert = value, convert }()
	o := New(e.Root, st, e.Providers, e.Schemas, e.Value, opts)
	o.asked, o.now = asked, e.now
	plan, err := o.Plan(ctx)
	if err != nil {
		return nil, err
	}
	return o.buildPlanFile(plan, pf.Tags, pf.SysTags)
}

// agreed is the part of own, the plan made now, that makes the changes of pf. A change that
// only own has is left out: pf did not show it.
func (e *Engine) agreed(pf, own *PlanFile) (*PlanFile, error) {
	mine := map[string]savedChange{}
	for _, sc := range own.Changes {
		mine[sc.Addr] = sc
	}
	shown, applied := map[string]bool{}, map[string]bool{}
	for _, sc := range pf.Changes {
		applied[sc.Addr] = sc.Applied
	}
	whole := !slices.Contains(slices.Collect(maps.Values(applied)), true)
	var reasons []string
	for _, sc := range pf.Changes {
		theirs, err := e.restoreChange(sc)
		if err != nil {
			return nil, err
		}
		if !pending(theirs) && !theirs.declared() || theirs.Applied {
			continue
		}
		shown[sc.Addr] = true
		now, ok := mine[sc.Addr]
		if !ok {
			if sc.Action != ActionMove { // a record that was moved already does not move again
				reasons = append(reasons, sc.Addr+": a plan made now does not change it")
			}
			continue
		}
		ours, err := e.restoreChange(now)
		if err != nil {
			return nil, err
		}
		if why := disagree(theirs, ours, whole); why != "" {
			reasons = append(reasons, sc.Addr+": "+why)
		}
	}
	if !slices.Equal(pf.Policies, own.Policies) {
		reasons = append(reasons, "a plan made now changes other policies")
	}
	if !slices.Equal(pf.Relabels, own.Relabels) {
		reasons = append(reasons, "a plan made now moves other records between providers")
	}
	if len(reasons) > 0 {
		return nil, WithCode(ExitStale, &ErrStalePlan{Reasons: reasons, Note: "Nothing was changed: no writer signed the plan, so it was compared with a plan made now."})
	}
	out := *own
	out.Created, out.Command, out.Actor, out.Reason, out.GitRevision = pf.Created, pf.Command, pf.Actor, pf.Reason, pf.GitRevision
	out.Digest, out.Sealed, out.sealer, out.ApplyTxn, out.Reservation = pf.Digest, pf.Sealed, pf.sealer, pf.ApplyTxn, pf.Reservation
	out.Changes = nil
	for _, sc := range own.Changes {
		ch, err := e.restoreChange(sc)
		if err != nil {
			return nil, err
		}
		if !applied[sc.Addr] && (shown[sc.Addr] || !pending(ch) && !ch.declared()) {
			out.Changes = append(out.Changes, sc)
		}
	}
	for _, sc := range pf.Changes {
		if sc.Applied {
			out.Changes = append(out.Changes, sc)
		}
	}
	return &out, nil
}

// disagree says how the change of a saved plan differs from the one that this engine plans,
// or "". whole says that no change of the plan was applied yet, so that what the saved plan
// calls unknown has to be unknown still.
func disagree(theirs, ours *Change, whole bool) string {
	switch {
	case theirs.Action != ours.Action:
		return fmt.Sprintf("the saved plan would %s it, a plan made now would %s it", theirs.Action, ours.Action)
	case theirs.MovedFrom != ours.MovedFrom:
		return fmt.Sprintf("the saved plan moves %s here, a plan made now moves %s", theirs.MovedFrom, ours.MovedFrom)
	case ours.Imported && theirs.ImportID != ours.ImportID:
		return fmt.Sprintf("the saved plan imports %q, a plan made now imports %q", theirs.ImportID, ours.ImportID)
	case theirs.Action == ActionMove:
		return ""
	}
	if a, b := idOf(theirs, theirs.Prior), idOf(ours, ours.Prior); a != b {
		return fmt.Sprintf("the saved plan shows the object %q, the state records %q", a, b)
	}
	var attrs []string
	switch theirs.Action {
	case ActionCreate, ActionUpdate:
		attrs = disagreeing(theirs.Prior, theirs.Planned, ours.Prior, ours.Planned, whole)
	case ActionReplace:
		null := tftypes.NewValue(tftypes.DynamicPseudoType, nil)
		attrs = disagreeing(null, theirs.PlannedCreate, null, ours.PlannedCreate, whole)
	}
	if len(attrs) > 0 {
		return "a plan made now differs in " + strings.Join(attrs, ", ")
	}
	return ""
}

// disagreeing lists the attributes in which two planned objects differ. An attribute that
// each plan leaves as it read it is not one of them: the object changed it by itself between
// the two plans, and the apply goes by the later read.
func disagreeing(savedPrior, saved, ownPrior, own tftypes.Value, whole bool) []string {
	sm, om, sp, op := attributesOf(saved), attributesOf(own), attributesOf(savedPrior), attributesOf(ownPrior)
	var out []string
	for _, name := range slices.Sorted(maps.Keys(om)) {
		s, ok := sm[name]
		if !ok {
			out = append(out, name)
			continue
		}
		o := om[name]
		if consistent(s, o) && (!whole || consistent(o, s)) {
			continue
		}
		before, had := sp[name]
		now, has := op[name]
		if had && has && s.Equal(before) && o.Equal(now) {
			continue
		}
		out = append(out, name)
	}
	return out
}

// attributesOf is the attributes of an object, none for a null or unknown one.
func attributesOf(v tftypes.Value) map[string]tftypes.Value {
	var m map[string]tftypes.Value
	if v.Type() == nil || !v.IsKnown() || v.IsNull() || v.As(&m) != nil {
		return nil
	}
	return m
}
