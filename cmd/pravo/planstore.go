package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/pravo-systems/pravo/internal/engine"
	"github.com/pravo-systems/pravo/internal/report"
	"github.com/pravo-systems/pravo/internal/state"
	"github.com/pravo-systems/pravo/internal/ui"
	"github.com/pravo-systems/pravo/pravo"
)

// opportunisticGC is the most plans that "plan --store" removes on its way.
const opportunisticGC = pravo.OpportunisticGC

// planCommands are the subcommands of "pravo plan" that work on stored plans.
func planCommands(rt *runContext) []*cobra.Command {
	return []*cobra.Command{planListCmd(rt), planShowCmd(rt), planPullCmd(rt), planApproveCmd(rt), planGCCmd(rt)}
}

// parseSpan reads a length of time: a number and a unit, as in 90m, 36h or 7d.
func parseSpan(flag, v string) (time.Duration, error) {
	n, isDays := strings.CutSuffix(v, "d")
	if isDays {
		days, err := strconv.ParseFloat(n, 64)
		if err != nil || days < 0 {
			return 0, fmt.Errorf("--%s %q: want a length of time such as 90m, 36h or 7d", flag, v)
		}
		return time.Duration(days * float64(24*time.Hour)), nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("--%s %q: want a length of time such as 90m, 36h or 7d", flag, v)
	}
	return d, nil
}

// openPlanStore loads the specification, only to find the state, and opens the
// plan store in it. Nothing is installed or evaluated beyond the specification.
// write opens the state for changes; otherwise nothing is created or changed.
func openPlanStore(ctx context.Context, rt *runContext, write bool) (*state.Store, *engine.PlanStore, error) {
	root, err := loadRoot(rt)
	if err != nil {
		return nil, nil, err
	}
	var st *state.Store
	if write {
		st, err = openStateEdit(ctx, rt, root)
	} else {
		st, err = openStateReadOnly(ctx, rt, root)
	}
	if err != nil {
		return nil, nil, err
	}
	return st, engine.NewPlanStoreFor(st), nil
}

// storedPlanJSON is how --json describes a stored plan.
type storedPlanJSON struct {
	ID          string            `json:"id"`
	Status      engine.PlanStatus `json:"status"`
	Author      string            `json:"author"`
	Actor       string            `json:"actor,omitempty"`
	Reason      string            `json:"reason,omitempty"`
	Command     string            `json:"command,omitempty"`
	GitRevision string            `json:"git_revision,omitempty"`
	Created     time.Time         `json:"created"`
	Expires     time.Time         `json:"expires"`
	// Kinds say what the plan changes: resources, outputs, moves, imports, policies.
	Kinds        []string             `json:"kinds"`
	Summary      engine.PlanCounts    `json:"summary"`
	Changes      []engine.PlanTouch   `json:"changes"`
	Policies     []engine.PolicyEntry `json:"policies,omitempty"`
	Applied      int                  `json:"applied,omitempty"`
	StaleReasons []string             `json:"stale_reasons,omitempty"`
	// Conflicts, ApplyOnly and ApplyOnlyCommand describe a partly-stale plan: the
	// changes that cannot be applied now, with the reasons; the addresses that
	// "--only" takes to apply the rest, and the command that does it.
	Conflicts        map[string][]string     `json:"conflicts,omitempty"`
	ApplyOnly        []string                `json:"apply_only,omitempty"`
	ApplyOnlyCommand string                  `json:"apply_only_command,omitempty"`
	Reservation      *engine.ReservationView `json:"reservation,omitempty"`
	// BeingCollected is set while a collection holds the plan: an apply from it is refused.
	BeingCollected bool   `json:"being_collected,omitempty"`
	Size           int    `json:"size"`
	ApplyCommand   string `json:"apply_command"`
}

func storedPlanView(e *engine.PlanEntry) storedPlanJSON {
	m := e.Meta
	v := storedPlanJSON{
		ID: m.ID, Status: e.Status, Author: m.Author, Actor: m.Actor, Reason: m.Reason, Command: m.Command, GitRevision: m.GitRevision,
		Created: m.Created, Expires: m.Expires, Kinds: append([]string{}, m.Kinds...), Summary: m.Summary, Changes: m.Changes, Policies: m.Policies, Applied: e.AppliedCount(),
		StaleReasons: e.Reasons, Reservation: m.Reservation, BeingCollected: e.Progress.BeingCollected(time.Now()), Size: m.Size, ApplyCommand: m.ApplyCommand(),
	}
	if e.Status == engine.PlanPartlyStale {
		// The reasons of a partly-stale plan are its conflicts.
		v.StaleReasons, v.Conflicts, v.ApplyOnly, v.ApplyOnlyCommand = nil, e.Conflicts, e.Live, e.ApplyLiveCommand()
	}
	return v
}

// counts writes the numbers of a plan as the plan prints its summary: +2 ~1 -0. A plan
// that changes policies says how many, so that one that changes nothing else is not
// read as one that does nothing: +0 ~0 -0, 2 policies.
func counts(m *engine.PlanMeta) string {
	c := fmt.Sprintf("+%d ~%d -%d", m.Summary.Add, m.Summary.Change, m.Summary.Destroy)
	if n := len(m.Policies); n > 0 {
		c += fmt.Sprintf(", %d %s", n, map[bool]string{true: "policy", false: "policies"}[n == 1])
	}
	// A plan that changes no resource says what it changes instead: +0 ~0 -0, outputs.
	if !slices.Contains(m.Kinds, engine.KindResources) {
		for _, k := range m.Kinds {
			if k != engine.KindPolicies {
				c = fmt.Sprintf("%s, %s", c, k)
			}
		}
	}
	return c
}

// since writes how long ago t was.
func since(t time.Time) string {
	d := time.Since(t)
	if d < time.Minute {
		return "just now"
	}
	return engine.DurationText(d) + " ago"
}

// expiry writes when an unapplied plan is collected.
func expiry(m *engine.PlanMeta) string {
	d := time.Until(m.Expires)
	if d <= 0 {
		return "expired " + engine.DurationText(-d) + " ago"
	}
	return "expires in " + engine.DurationText(d)
}

func statusText(rt *runContext, s engine.PlanStatus) string {
	switch s {
	case engine.PlanPending:
		return rt.out.C(ui.Green, string(s))
	case engine.PlanPartial, engine.PlanPartlyStale:
		return rt.out.C(ui.Yellow, string(s))
	case engine.PlanStale, engine.PlanExpired:
		return rt.out.C(ui.Red, string(s))
	}
	return rt.out.C(ui.Dim, string(s))
}

func planListCmd(rt *runContext) *cobra.Command {
	var pending, all bool
	var touching string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the plans stored in the state",
		Args:  noArgs,
		Long: `Lists the plans that were stored with "pravo plan --store": who made each, how
long ago, where it stands and what it changes. A plan stands as pending (it can
be applied), partial (some of it was applied and the rest can be), partly-stale
(the state moved on under some of the changes, and the others can be applied by
name with --only), stale (the state moved on, so it can no longer be applied),
applied, or expired.

By default the plans that can still be applied, all of them or a part, are
listed. --all lists every plan that has not been collected yet. A plan is judged
by the state alone; the configuration and the providers are compared when the
plan is applied.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if pending && all {
				return errors.New("--pending and --all exclude each other")
			}
			st, ps, err := openPlanStore(cmd.Context(), rt, false)
			if err != nil {
				return err
			}
			entries, skipped, err := ps.EntriesAndSkipped(cmd.Context(), engine.PlanCheckFor(st))
			if err != nil {
				return err
			}
			unsealed := unsealedPlans(entries)
			if touching != "" {
				entries = engine.Touching(entries, touching)
			}
			var shown []*engine.PlanEntry
			for _, e := range entries {
				if all || e.Status.Open() {
					shown = append(shown, e)
				}
			}
			if rt.flags.JSON {
				list := make([]storedPlanJSON, 0, len(shown))
				for _, e := range shown {
					list = append(list, storedPlanView(e))
				}
				doc := map[string]any{"plans": list}
				if len(skipped) > 0 {
					doc["unreadable"] = unreadablePlans(skipped)
				}
				if len(unsealed) > 0 {
					doc["unsealed"] = unsealed
				}
				return emitJSON(doc)
			}
			defer warnUnreadable(rt, skipped)
			defer warnUnsealed(rt, unsealed)
			if len(shown) == 0 {
				switch {
				case touching != "":
					rt.out.Println("No stored plan changes " + touching + ".")
				case len(entries) > 0:
					rt.out.Println("No stored plan can be applied. \"pravo plan list --all\" lists the others.")
				default:
					rt.out.Println("No plans are stored. \"pravo plan --store\" stores one.")
				}
				return nil
			}
			width, ageWidth, countWidth, statusWidth := 0, 0, 0, 7
			for _, e := range shown {
				statusWidth = max(statusWidth, len(e.Status))
				width = max(width, len(e.Meta.Author))
				ageWidth = max(ageWidth, len(since(e.Meta.Created)))
				countWidth = max(countWidth, len(counts(e.Meta)))
			}
			for _, e := range shown {
				m := e.Meta
				note := expiry(m)
				switch {
				case e.Status == engine.PlanApplied:
					note = "applied " + since(*e.Progress.DoneAt)
				case e.Status == engine.PlanPartlyStale:
					note = fmt.Sprintf("%d of %d unapplied changes conflict: %s; apply with %s", len(e.Conflicts), e.Unapplied(), e.FirstConflict(), e.OnlyFlag())
				case len(e.Reasons) > 0:
					note = e.Reasons[0]
				case e.Status == engine.PlanPartial:
					note = fmt.Sprintf("%d of %d changes applied; %s", e.AppliedCount(), len(m.Changes), expiry(m))
				}
				if r := m.Reservation; r != nil && r.Until.After(time.Now()) && e.Status.Open() {
					note += "; reserved until " + r.Until.Local().Format("15:04")
				}
				rt.out.Printf("%s  %s  %-*s  %-*s  %-*s  %s\n", m.ID, pad(statusText(rt, e.Status), string(e.Status), statusWidth), width, ui.Safe(m.Author), ageWidth, since(m.Created), countWidth, counts(m), rt.out.C(ui.Dim, note))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&pending, "pending", false, "list the plans that can still be applied (the default)")
	cmd.Flags().BoolVar(&all, "all", false, "list every stored plan, including stale, applied and expired ones")
	cmd.Flags().StringVar(&touching, "touching", "", "list the plans that change this resource, e.g. aws_s3_bucket.logs")
	return cmd
}

type unreadablePlanJSON struct {
	ID    string `json:"id"`
	Error string `json:"error"`
}

func unreadablePlans(skipped []engine.SkippedPlan) []unreadablePlanJSON {
	out := make([]unreadablePlanJSON, 0, len(skipped))
	for _, sk := range skipped {
		out = append(out, unreadablePlanJSON{ID: sk.ID, Error: sk.Err.Error()})
	}
	return out
}

// unsealedPlans returns the ids of the plans of a sealed state that were stored
// before it was sealed and are not sealed yet.
func unsealedPlans(entries []*engine.PlanEntry) []string {
	var ids []string
	for _, e := range entries {
		if e.Meta != nil && e.Meta.Unsealed {
			ids = append(ids, e.Meta.ID)
		}
	}
	sort.Strings(ids)
	return ids
}

// warnUnsealed says which stored plans are not sealed in a sealed state.
func warnUnsealed(rt *runContext, ids []string) {
	if len(ids) == 0 {
		return
	}
	rt.out.Warning(fmt.Sprintf("stored before the state was sealed and not sealed: %s. Anyone who can read the bucket can read their values; \"pravo protect rewrap --all\" seals the plans that nothing uses", strings.Join(ids, ", ")))
}

// warnUnreadable says which stored plans a listing could not read, and why.
func warnUnreadable(rt *runContext, skipped []engine.SkippedPlan) {
	for _, sk := range skipped {
		rt.out.Warning(fmt.Sprintf("%s is not listed: %v", sk.ID, sk.Err))
	}
}

// pad adds spaces to the coloured text of a word, so that columns line up, as
// if the word were not coloured.
func pad(coloured, plain string, width int) string {
	if n := width - len(plain); n > 0 {
		return coloured + strings.Repeat(" ", n)
	}
	return coloured
}

func planShowCmd(rt *runContext) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "show <plan-id>",
		Short: "Print a plan stored in the state",
		Args:  cobra.ExactArgs(1),
		Long:  "Prints a stored plan as \"pravo show\" prints a plan file, after a header that says who made it, when it expires and how to apply it. Give the -t and -T that the plan was made with.",
		RunE: func(cmd *cobra.Command, args []string) error {
			return showStored(rt, cmd, args[0])
		},
	}
	addWithholdFlag(rt, cmd)
	return cmd
}

func planPullCmd(rt *runContext) *cobra.Command {
	return &cobra.Command{
		Use:   "pull <plan-id> <file>",
		Short: "Write a stored plan to a plan file",
		Args:  cobra.ExactArgs(2),
		Long: `Writes the plan to a file, as "pravo plan --out" would have written it, with the
changes already applied from it marked. The file can be applied, shown and sent
to someone, like any plan file. Applying the file records its progress in the
file and not in the state.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			_, ps, err := openPlanStore(cmd.Context(), rt, false)
			if err != nil {
				return err
			}
			id, err := ps.Resolve(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if err := ps.Pull(cmd.Context(), id, args[1]); err != nil {
				return err
			}
			if !rt.flags.JSON {
				rt.out.Printf("Wrote %s to %s. To apply exactly these actions, run:\n  pravo apply %s\n", id, args[1], args[1])
			} else {
				return emitJSON(map[string]any{"id": id, "planfile": args[1]})
			}
			return nil
		},
	}
}

// approveRefusal says why a plan with this status takes no approval.
func approveRefusal(s engine.PlanStatus) string {
	switch s {
	case engine.PlanApplied:
		return "was applied"
	case engine.PlanExpired:
		return "expired"
	case engine.PlanStale:
		return "is stale"
	}
	return "cannot be applied"
}

func planApproveCmd(rt *runContext) *cobra.Command {
	var webhook, comment string
	cmd := &cobra.Command{
		Use:   "approve <plan-id>",
		Short: "Approve a stored plan",
		Args:  cobra.ExactArgs(1),
		Long: `Signs an approval of a stored plan with your identity. A policy can ask for
approvals before a plan is applied (set approvals in its rule, see the policy
reference), and the apply counts the approvals of keys in the readers file
whose role suffices. The approval is for exactly this plan; a plan whose content changed
needs its own. A plan that was applied, has expired or is stale takes none (exit 3). A reader cannot approve. The key that stored the plan can sign,
but its approval counts only where the policy sets self. Give the -t and -T that the plan was made with. With --webhook
a plan.approved event is POSTed to that URL.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			st, ps, err := openPlanStore(ctx, rt, true)
			if err != nil {
				return err
			}
			if st.Protection().Sealed == nil {
				return errors.New("the state is not sealed: an approval is a signature (pravo protect init --encrypt)")
			}
			// An approval of a reader never counts, so it is not signed.
			if root, err := loadRoot(rt); err == nil {
				if msg, code := roleProblem(readersOf(rt, root), st, pravo.RoleWriter, "approve a plan"); msg != "" {
					return engine.WithCode(code, errors.New(msg))
				}
			}
			id, err := ps.Resolve(ctx, args[0])
			if err != nil {
				return err
			}
			// An approval of a plan that cannot be applied changes nothing, and would
			// read in the audit trail as if it came before the apply.
			entry, err := ps.Entry(ctx, id, engine.PlanCheckFor(st))
			if err != nil {
				return err
			}
			if !entry.Status.Open() {
				return engine.WithCode(engine.ExitStale, fmt.Errorf("%s %s; approving it changes nothing", id, approveRefusal(entry.Status)))
			}
			obj, err := ps.Approve(ctx, id, comment)
			if err != nil {
				return err
			}
			if webhook != "" {
				dir, _ := filepath.Abs(".")
				ev := planEvent{Event: eventApproved, By: obj.Signature.Signer, Plan: &planEventPlan{ID: id}}
				if err := sendPlanEvent(ctx, rt, webhook, dir, ev); err != nil {
					return err
				}
			}
			if rt.flags.JSON {
				return emitJSON(approvedJSON(id, obj))
			}
			rt.out.Printf("Approved %s as %s.\n", id, safeName(obj.Signature.Signer))
			approvalOutlook(ctx, rt, id, obj.Signature.Signer)
			return nil
		},
	}
	cmd.Flags().StringVar(&webhook, "webhook", "", "POST a plan.approved event as JSON to this URL")
	cmd.Flags().StringVar(&comment, "comment", "", "a line that says why you approve (at most 280 bytes), signed with the approval and shown beside it in the viewer")
	return cmd
}

// approvalOutlook tells, after an approval was stored, whether it counts under the policies in
// force and where the plan stands. It is best effort: a specification that does not load
// leaves the one line above as it was.
func approvalOutlook(ctx context.Context, rt *runContext, id, signer string) {
	s, err := newSession(ctx, rt, sessionOptions{install: true, schemas: true, loadState: true, readOnlyState: true})
	if err != nil {
		return
	}
	defer s.close()
	rd, err := readStored(ctx, s, id, "plan approve")
	if err != nil {
		return
	}
	eng := s.engine(rt, engine.Options{})
	approved, needs := storedPlanApprovals(ctx, rt, s, eng, rd.File, id)
	for _, part := range strings.Split(approved, ", ") {
		if strings.HasPrefix(part, safeName(signer)+" (") && strings.Contains(part, "does not count: ") {
			why := part[strings.Index(part, "does not count: ")+len("does not count: "):]
			rt.out.Println(rt.out.C(ui.Yellow, "Recorded, but it will not count: "+strings.TrimSuffix(why, ")")+"."))
		}
	}
	for _, n := range needs {
		rt.out.Println("Policy: " + n.String())
	}
}

func planGCCmd(rt *runContext) *cobra.Command {
	var dryRun bool
	var olderThan string
	cmd := &cobra.Command{
		Use:   "gc",
		Short: "Remove the stored plans that are no longer needed",
		Args:  noArgs,
		Long: `Removes stored plans that nobody will apply:

  - a plan that was not applied is removed when it expires, seven days after it
    was made unless "pravo plan --store --ttl" said otherwise;
  - a plan that cannot be applied any more because the state moved on is removed
    an hour after the first collection saw it so;
  - a plan that was applied completely is removed a day later;
  - with --older-than, a plan that was not applied and was made longer ago than
    that is removed too.

A plan that an apply is running from, that is being removed by another
collection, or that holds a reservation that has not ended is never removed.
Nothing but the objects of stored plans is removed. "pravo plan --store" runs a
small collection of its own.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			var opts engine.GCOptions
			if olderThan != "" {
				d, err := parseSpan("older-than", olderThan)
				if err != nil {
					return err
				}
				if d == 0 {
					return fmt.Errorf("--older-than %s: want a length of time above zero", olderThan)
				}
				opts.OlderThan = d
			}
			st, ps, err := openPlanStore(cmd.Context(), rt, false)
			if err != nil {
				return err
			}
			if !dryRun {
				// The state is opened for changes only when it holds a stored plan: a
				// state that has none is not made by a collection.
				keys, err := st.Backend().List(cmd.Context(), engine.PlanDir)
				if err != nil {
					return err
				}
				if len(keys) > 0 {
					if st, ps, err = openPlanStore(cmd.Context(), rt, true); err != nil {
						return err
					}
				}
			}
			opts.DryRun, opts.Owner, opts.Check = dryRun, collector(rt, st), engine.PlanCheckFor(st)
			res, err := ps.GC(cmd.Context(), opts)
			if err != nil {
				return err
			}
			if rt.flags.JSON {
				return emitJSON(res)
			}
			printGC(rt, res)
			return nil
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "say what would be removed and remove nothing")
	cmd.Flags().StringVar(&olderThan, "older-than", "", "also remove the plans that were not applied and were made longer ago than this (90m, 36h, 7d)")
	return cmd
}

// collector names this process in the claims that it makes on plans.
func collector(rt *runContext, st *state.Store) string { return pravo.ClaimOwner(st, rt.flags.Actor) }

func printGC(rt *runContext, res *engine.GCResult) {
	verb, none := "Removed", "No stored plan needs to be removed."
	if res.DryRun {
		verb = "Would remove"
	}
	if len(res.Removed) == 0 && len(res.Marked) == 0 && len(res.Kept) == 0 {
		rt.out.Println(none)
		return
	}
	list := func(items []engine.GCItem) {
		for _, it := range items {
			who := it.Author
			if who == "" {
				who = "-"
			}
			rt.out.Printf("  %s  %-10s %s\n", it.ID, ui.Safe(who), ui.Safe(it.Reason))
		}
	}
	if len(res.Removed) > 0 {
		rt.out.Printf("%s %s:\n", verb, plural(len(res.Removed), "stored plan", "stored plans"))
		list(res.Removed)
	}
	if len(res.Marked) > 0 {
		noun, pronoun := "plans", "them"
		if len(res.Marked) == 1 {
			noun, pronoun = "plan", "it"
		}
		if res.DryRun {
			rt.out.Printf("%d %s can no longer be applied; a collection would mark %s, and one that runs %s after it would remove %s:\n", len(res.Marked), noun, pronoun, engine.DurationText(engine.DefaultStaleGrace), pronoun)
		} else {
			rt.out.Printf("%d %s can no longer be applied; a collection that runs %s later removes %s:\n", len(res.Marked), noun, engine.DurationText(engine.DefaultStaleGrace), pronoun)
		}
		list(res.Marked)
	}
	if len(res.Kept) > 0 {
		be := "are"
		if len(res.Kept) == 1 {
			be = "is"
		}
		rt.out.Printf("Kept %s that would be removed but %s in use:\n", plural(len(res.Kept), "plan", "plans"), be)
		list(res.Kept)
	}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// storedPlan is what "plan --store" did, for the output.
type storedPlan = pravo.StoredPlan

// storedPlanDoc is the document that "plan --store --json" prints: the plan
// document, and what was stored.
type storedPlanDoc struct {
	*engine.View
	Stored *storedInfo `json:"stored,omitempty"`
}

type storedInfo struct {
	ID           string              `json:"id"`
	Expires      time.Time           `json:"expires"`
	ApplyCommand string              `json:"apply_command"`
	Overlaps     []storedOverlapJSON `json:"overlaps,omitempty"`
	Removed      []engine.GCItem     `json:"removed,omitempty"`
}

type storedOverlapJSON struct {
	ID     string   `json:"id"`
	Author string   `json:"author"`
	Addrs  []string `json:"addrs"`
	// Changes are what the other plan changes and this one reads; ReadBy what this one changes and the other reads.
	Changes []string `json:"changes,omitempty"`
	ReadBy  []string `json:"read_by,omitempty"`
}

func storedInfoOf(sp *storedPlan) *storedInfo {
	info := &storedInfo{ID: sp.Meta.ID, Expires: sp.Meta.Expires, ApplyCommand: sp.Meta.ApplyCommand(), Removed: sp.Removed}
	for _, o := range sp.Overlaps {
		info.Overlaps = append(info.Overlaps, storedOverlapJSON{ID: o.Plan.ID, Author: o.Plan.Author, Addrs: o.Addrs, Changes: o.Changes, ReadBy: o.ReadBy})
	}
	return info
}

// planWorth says whether a plan is worth storing: applying it would change the state, whether
// by resources, outputs, moves, imports or policies. A plan that would change nothing is not.
func planWorth(plan *engine.Plan) bool { return len(plan.Kinds()) > 0 }

// warnOverlaps tells who else has a plan that changes the same resources. It
// only tells: the plans are not touched.
func warnOverlaps(rt *runContext, overlaps []engine.Overlap) {
	names := func(addrs []string) string {
		if len(addrs) > 4 {
			return strings.Join(addrs[:4], ", ") + fmt.Sprintf(", and %d more", len(addrs)-4)
		}
		return strings.Join(addrs, ", ")
	}
	for _, o := range overlaps {
		m := o.Plan
		var parts []string
		if len(o.Addrs) > 0 {
			parts = append(parts, fmt.Sprintf("also changes %d of these resources: %s", len(o.Addrs), names(o.Addrs)))
		}
		if len(o.Changes) > 0 {
			parts = append(parts, fmt.Sprintf("changes %s, which this plan reads", names(o.Changes)))
		}
		if len(o.ReadBy) > 0 {
			parts = append(parts, fmt.Sprintf("reads %s, which this plan changes", names(o.ReadBy)))
		}
		rt.out.Warning(fmt.Sprintf("%s by %s (%s) %s", m.ID, ui.Safe(m.Author), since(m.Created), strings.Join(parts, "; ")))
	}
}

// printStored says where the plan is stored and how to apply it.
func printStored(rt *runContext, sp *storedPlan) {
	rt.out.Println()
	warnOverlaps(rt, sp.Overlaps)
	// A plan of resources is the usual one and needs no word. One that changes something else
	// says what, so that no one reads "No changes" above it as a plan that does nothing.
	if k := sp.Meta.Kinds; len(k) > 0 && (len(k) != 1 || k[0] != engine.KindResources) {
		rt.out.Printf("The plan changes: %s.\n", strings.Join(k, ", "))
	}
	rt.out.Printf("Stored the plan as %s; unless it is applied it is removed after %s. To apply exactly these actions, run:\n  %s\n",
		rt.out.C(ui.Bold, sp.Meta.ID), engine.SpanText(sp.Meta.Expires.Sub(sp.Meta.Created)), sp.Meta.ApplyCommand())
	if n := len(sp.Removed); n > 0 {
		was := "were"
		if n == 1 {
			was = "was"
		}
		rt.out.Println(rt.out.C(ui.Dim, fmt.Sprintf("Removed %s that %s no longer needed.", plural(n, "stored plan", "stored plans"), was)))
	}
}

// readStored resolves a reference to a stored plan, checks that this command
// has the tags the plan was made with, and reads the plan with what was applied
// from it. The state must be open: s.
func readStored(ctx context.Context, s *session, ref, verb string) (*pravo.StoredPlanRead, error) {
	return s.ws.ReadStoredPlan(ctx, ref, verb)
}

// showStored prints a stored plan.
func showStored(rt *runContext, cmd *cobra.Command, ref string) error {
	ctx := cmd.Context()
	s, err := newSession(ctx, rt, sessionOptions{install: true, schemas: true, loadState: true, readOnlyState: true})
	if err != nil {
		return err
	}
	defer s.close()
	rd, err := readStored(ctx, s, ref, "plan show")
	if err != nil {
		return err
	}
	pf, entry := rd.File, rd.Entry
	eng := s.engine(rt, engine.Options{})
	plan, stale, err := loadToShow(eng, pf)
	if err != nil {
		return err
	}
	sigs, sigNote := storedPlanSignatures(ctx, rt, s, entry.Meta.ID)
	if rt.flags.Markdown {
		v := showView(rt, eng, plan, pf, false)
		m := entry.Meta
		opts := report.PlanOptions{Title: "Stored plan", ID: m.ID, Status: string(entry.Status)}
		if sigNote == "" && sigs != nil {
			opts.Signed = planSigsText(sigs)
		}
		opts.Approved, opts.Needs = approvalNeeds(ctx, rt, s, eng, pf, m.ID)
		switch {
		case stale != nil:
			opts.Stale = stale.Reasons
		case len(entry.Reasons) > 0:
			opts.Stale = entry.Reasons
		case entry.Status.Open():
			opts.Apply = m.ApplyCommand()
		}
		if err := eng.JudgeFile(ctx, pf); err != nil {
			opts.Refused = refusal(err)
		}
		return emitMarkdown(report.Plan(v, opts))
	}
	if rt.flags.JSON {
		doc := map[string]any{"plan_id": entry.Meta.ID, "stored": storedPlanView(entry), "stale": stale, "plan": showView(rt, eng, plan, pf, true)}
		if sigs != nil || sigNote != "" {
			doc["signatures"] = planSigsJSON(sigs, sigNote)
		}
		return emitJSON(doc)
	}
	m := entry.Meta
	rt.out.Printf("%s %s by %s, %s (%s)", rt.out.C(ui.Bold, "Stored plan"), m.ID, ui.Safe(m.Author), since(m.Created), statusText(rt, entry.Status))
	rt.out.Println()
	if m.Reason != "" {
		rt.out.Printf("  reason:  %s\n", ui.Safe(m.Reason))
	}
	rt.out.Printf("  command: %s\n", ui.Safe(m.CommandText()))
	printKinds(rt, plan)
	if m.GitRevision != "" {
		rt.out.Printf("  git:     %s\n", ui.Safe(m.GitRevision))
	}
	if sigNote != "" {
		rt.out.Printf("  signed:  %s\n", rt.out.C(ui.Dim, sigNote))
	} else if sigs != nil {
		rt.out.Printf("  signed:  %s\n", planSigsText(sigs))
	}
	printApprovals(ctx, rt, s, eng, pf, entry.Meta.ID)
	if entry.Status.Open() || entry.Status == engine.PlanStale {
		rt.out.Printf("  %s\n", expiry(m))
	}
	if n := entry.AppliedCount(); n > 0 {
		rt.out.Printf("  %d of %d changes applied\n", n, len(m.Changes))
	}
	if r := m.Reservation; r != nil && r.Until.After(time.Now()) {
		rt.out.Printf("  reserved until %s: %s\n", r.Until.Local().Format(time.RFC3339), strings.Join(r.Addrs, ", "))
	}
	collecting := entry.Progress.BeingCollected(time.Now())
	switch {
	case collecting:
		// a collection holds the plan: an apply is refused until the claim lapses, so no command is offered
	case entry.Status == engine.PlanPartlyStale:
		rt.out.Printf("  apply:   %s\n", entry.ApplyLiveCommand())
	case entry.Status.Open():
		rt.out.Printf("  apply:   %s\n", m.ApplyCommand())
	}
	if collecting {
		rt.out.Warning("a collection is removing this plan, so it cannot be applied; make it again with \"pravo plan --store\"")
	}
	switch {
	case entry.Status == engine.PlanPartlyStale:
		printConflicts(rt, entry, stale)
	case stale != nil:
		rt.out.Warning("this plan can no longer be applied: " + strings.Join(stale.Reasons, "; "))
	case len(entry.Reasons) > 0:
		rt.out.Warning("this plan can no longer be applied: " + strings.Join(entry.Reasons, "; "))
	}
	rt.out.RenderPlan(plan)
	if err := eng.JudgeFile(ctx, pf); err != nil {
		rt.out.Warning("the policies in force would refuse this plan: " + err.Error())
	}
	return nil
}

// approvalNeeds is printApprovals for the report of a stored plan: who approved it, and
// what the policies ask of it.
func approvalNeeds(ctx context.Context, rt *runContext, s *session, eng *engine.Engine, pf *engine.PlanFile, id string) (approved string, needs []report.Need) {
	approved, standings := storedPlanApprovals(ctx, rt, s, eng, pf, id)
	for _, n := range standings {
		needs = append(needs, report.Need{Ask: n.Ask, Have: n.Have, Met: n.Met, Approve: n.approve()})
	}
	return approved, needs
}

// printApprovals prints what the policies ask of a stored plan and who approved it.
func printApprovals(ctx context.Context, rt *runContext, s *session, eng *engine.Engine, pf *engine.PlanFile, id string) {
	text, needs := storedPlanApprovals(ctx, rt, s, eng, pf, id)
	for _, n := range needs {
		rt.out.Printf("  approvals: %s\n", n.String())
	}
	if text != "" {
		rt.out.Printf("  approved: %s\n", text)
	}
}

// printConflicts says which changes of a partly-stale plan cannot be applied and
// why. The command above it applies the others. stale holds what the plan finds
// changed when it is loaded as a whole; what it adds to the conflicts, such as a
// configuration that changed, keeps the rest of the plan from being applied from
// here as well.
func printConflicts(rt *runContext, entry *engine.PlanEntry, stale *engine.ErrStalePlan) {
	rt.out.Warning(fmt.Sprintf("%d of %d unapplied changes conflict with the state and are left out of the command above:", len(entry.Conflicts), entry.Unapplied()))
	addrs := make([]string, 0, len(entry.Conflicts))
	for addr := range entry.Conflicts {
		addrs = append(addrs, addr)
	}
	sort.Strings(addrs)
	known := map[string]bool{}
	for _, addr := range addrs {
		for _, r := range entry.Conflicts[addr] {
			known[r] = true
			rt.out.Printf("  - %s\n", r)
		}
	}
	if stale == nil {
		return
	}
	var others []string
	for _, r := range stale.Reasons {
		if !known[r] {
			others = append(others, r)
		}
	}
	if len(others) > 0 {
		rt.out.Warning("this plan can no longer be applied from here: " + strings.Join(others, "; "))
	}
}

// applyStored applies a plan that is stored in the state. The checks are those of
// a plan file; besides them the plan must not have expired.
func applyStored(rt *runContext, cmd *cobra.Command, ref, refresh string, full bool, only []string, webhook string, allowCreate []string) error {
	ctx := cmd.Context()
	streamEvents = true
	if cmd.Flags().Changed("refresh") || full {
		return errors.New("-refresh and -full do not apply to a stored plan")
	}
	s, err := newSession(ctx, rt, sessionOptions{install: true, schemas: true, loadState: true, write: true})
	if err != nil {
		return err
	}
	defer s.close()
	o := pravo.ApplyStoredOptions{
		Only: only,
		Tune: func(o *engine.Options) {
			s.readersInto(rt, o)
			o.AllowCreate = allowCreate
			showEvents(rt, o)
		},
		Selected: func(id string, selected, left int) { reportSelected(rt, id, selected, left) },
	}
	res, err := s.ws.ApplyStored(ctx, ref, o)
	if webhook != "" && (err != nil || res != nil && !res.NothingLeft) {
		ev := planEvent{Event: eventApplied, Plan: &planEventPlan{ID: ref}}
		if res != nil && res.Meta != nil {
			ev.Plan = storedEventPlan(res.Meta)
		}
		if err != nil {
			ev.Event, ev.Reason = eventRefused, err.Error()
		}
		if hookErr := sendPlanEvent(ctx, rt, webhook, s.ws.Root().Dir, ev); hookErr != nil && err == nil {
			err = hookErr
		}
	}
	md := report.ApplyOptions{Name: ref, Err: err}
	if res != nil {
		md.Name, md.Destroy, md.Steps, md.Result, md.NothingLeft, md.Left, md.Again = res.ID, res.Destroy, res.Changes, res.Result, res.NothingLeft, res.Left, res.Again
		if res.Meta != nil {
			md.Reason, md.Revision = res.Meta.Reason, res.Meta.GitRevision
		}
		if res.Partial != nil {
			md.Next = res.Partial.Next
		}
	}
	applyMarkdown(rt, md)
	if res != nil {
		if res.Partial != nil {
			reportPartial(rt, res.Partial, res.ID)
		}
		if err == nil {
			if res.NothingLeft {
				reportNothingLeft(rt, "plan", res.ID)
			} else {
				reportApply(rt, res.Result, res.Destroy, "plan", res.ID, res.Again, res.Left)
				if res.Result != nil && res.Result.Deferred > 0 && !res.Destroy {
					return storeFollowUp(ctx, rt, s, res.ID, res.Result.Deferred)
				}
			}
		}
	}
	return err
}

// printKinds says what a stored plan changes, from the plan itself.
func printKinds(rt *runContext, plan *engine.Plan) {
	if kinds := plan.Kinds(); len(kinds) > 0 {
		rt.out.Printf("  changes: %s\n", strings.Join(kinds, ", "))
	}
}

// approvedJSON is what "plan approve --json" prints.
func approvedJSON(id string, obj *engine.PlanSignature) map[string]any {
	out := map[string]any{"id": id, "approved_by": obj.Signature.Signer, "at": obj.At}
	if obj.Comment != "" {
		out["comment"] = obj.Comment
	}
	return out
}
