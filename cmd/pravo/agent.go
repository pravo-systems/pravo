package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/pravo-systems/pravo/internal/config"
	"github.com/pravo-systems/pravo/internal/engine"
	"github.com/pravo-systems/pravo/internal/registry"
	"github.com/pravo-systems/pravo/internal/report"
	"github.com/pravo-systems/pravo/internal/schema"
	"github.com/pravo-systems/pravo/internal/ui"
	"github.com/pravo-systems/pravo/pravo"
)

// Machine-facing surface: JSON output, attribution, explanations.

// streamEvents makes --json stream progress as NDJSON (apply, destroy).
var streamEvents bool

// livePlan makes a command that only plans draw the plan as it runs on a terminal.
var livePlan bool

// jsonText encodes v as JSON for a person or a program to read. The characters
// <, > and & are written as they are and not as \u003c, \u003e and \u0026, also
// inside a value that is already encoded (a json.RawMessage, such as a
// recorded attribute). The text ends with a newline.
func jsonText(v any, indent bool) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if indent {
		enc.SetIndent("", "  ")
	}
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return unescapeHTML(buf.Bytes()), nil
}

// unescapeHTML writes the characters <, > and & of the strings of a JSON text
// as themselves where the text has them as \u003c, \u003e and \u0026. The text
// stays valid JSON: these three are ordinary characters in a string. Every
// backslash starts a pair, so a backslash that is itself escaped (\\u003c)
// is left alone.
func unescapeHTML(b []byte) []byte {
	if !bytes.Contains(b, []byte(`\u00`)) {
		return b
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		if b[i] != '\\' || i+1 >= len(b) {
			out = append(out, b[i])
			continue
		}
		if b[i+1] == 'u' && i+6 <= len(b) {
			switch strings.ToLower(string(b[i+2 : i+6])) {
			case "003c":
				out, i = append(out, '<'), i+5
				continue
			case "003e":
				out, i = append(out, '>'), i+5
				continue
			case "0026":
				out, i = append(out, '&'), i+5
				continue
			}
		}
		out, i = append(out, b[i], b[i+1]), i+1
	}
	return out
}

// emitJSON writes one JSON document to stdout.
func emitJSON(v any) error {
	b, err := jsonText(v, true)
	if err != nil {
		return err
	}
	_, err = os.Stdout.Write(b)
	return err
}

// emitMarkdown writes a Markdown document to stdout.
func emitMarkdown(text string) error {
	_, err := os.Stdout.WriteString(text)
	return err
}

// checkMarkdown refuses --markdown with --json: stdout carries one of them.
func checkMarkdown(rt *runContext) error {
	if rt.flags.Markdown && rt.flags.JSON {
		return errors.New("--markdown and --json both write stdout: give one of them")
	}
	return nil
}

// refusal is the text of the error of a policy, or empty.
func refusal(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// emitLine writes one NDJSON line to stdout.
func emitLine(v any) {
	b, err := jsonText(v, false)
	if err != nil {
		return
	}
	os.Stdout.Write(b)
}

// exitCodeOf is the exit code of a failed command: the library decides, so that a
// program built on it ends with the same code.
func exitCodeOf(err error) int {
	return int(pravo.CodeOf(err))
}

// ---------- pravo schema ----------

func schemaCmd(rt *runContext) *cobra.Command {
	var required, discovery bool
	cmd := &cobra.Command{
		Use:   "schema <type> [<type>...]",
		Short: "Print the CUE definition of resource, data source, ephemeral, discovery or function types",
		Long: `Prints the generated CUE definition of one or more types, with the
provider's documentation as comments. The provider is inferred from the type
prefix (random_pet -> random) or given explicitly as provider/type, where
provider is its local name in the specification. A type written with the
address of its provider, as in hashicorp/random/random_pet, needs no
specification: pravo installs the provider if it is not installed and prints
the type from any directory. With -required only the attributes that must be
set are shown, which is the shortest useful description for writing a
specification. With --json the definitions are returned as {"type":
"...cue..."}.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			targets, err := parseSchemaArgs(args)
			if err != nil {
				return engine.WithCode(engine.ExitInvalid, err)
			}
			var s *session
			if targets[0].src != nil {
				// Every type names its provider: no specification is needed.
				var cleanup func()
				if s, cleanup, err = rootlessSession(cmd.Context(), rt, targets); err != nil {
					return err
				}
				defer cleanup()
			} else {
				if s, err = newSession(cmd.Context(), rt, sessionOptions{install: true}); err != nil {
					var none *config.NoSpecificationError
					if errors.As(err, &none) {
						err = fmt.Errorf("%w\n\nhint: this directory has no specification. To print a type without one, name its provider: pravo schema hashicorp/random/random_pet", err)
					}
					return err
				}
				defer s.close()
			}
			results := map[string]string{}
			for _, t := range targets {
				if _, ok := s.providers.Resolved[t.local]; !ok {
					return engine.WithCode(engine.ExitInvalid, fmt.Errorf("no provider %q for type %s; declare a provider struct for it, or name its address: NAMESPACE/TYPE/%s", t.local, t.typ, t.typ))
				}
				if t.bare {
					var sources []registry.Source
					for _, rp := range s.providers.Resolved {
						sources = append(sources, rp.Req.Source)
					}
					if err := checkPrefix(t, sources); err != nil {
						return engine.WithCode(engine.ExitInvalid, err)
					}
				}
				ps, err := s.providers.Schema(cmd.Context(), t.local)
				if err != nil {
					return err
				}
				text, err := schemaText(ps, t.typ, required, discovery, s.providers.Resolved[t.local].Req.Source)
				if err != nil {
					return engine.WithCode(engine.ExitInvalid, err)
				}
				results[t.arg] = text
			}
			if rt.flags.JSON {
				return emitJSON(results)
			}
			for _, arg := range args {
				fmt.Print(results[arg])
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&required, "required", false, "show only required attributes")
	cmd.Flags().BoolVar(&discovery, "discovery", false, "show the discovery of a type that the provider can list")
	addTagFlags(rt, cmd)
	return cmd
}

func schemaText(ps *schema.ProviderSchema, typ string, required, discovery bool, source registry.Source) (string, error) {
	opts := schema.GenOptions{Resources: []string{}, DataSources: []string{}, Ephemerals: []string{}, Discoveries: []string{}, Functions: []string{}, Source: source.String()}
	var kind string
	switch {
	case discovery:
		if ps.ListResource(typ) == nil {
			return "", fmt.Errorf("the provider cannot list %q, so there is no discovery of it", typ)
		}
		opts.Discoveries, kind = []string{typ}, "discovery"
	case ps.Resource(typ) != nil:
		opts.Resources, kind = []string{typ}, "resource"
	case ps.DataSource(typ) != nil:
		opts.DataSources, kind = []string{typ}, "data"
	case ps.Ephemeral(typ) != nil:
		opts.Ephemerals, kind = []string{typ}, "ephemeral"
	case ps.Function(typ) != nil:
		opts.Functions, kind = []string{typ}, "call"
	default:
		return "", fmt.Errorf("the provider has no type %q", typ)
	}
	if required {
		filtered := &schema.ProviderSchema{
			Provider: ps.Provider, ProviderMeta: ps.ProviderMeta,
			Resources: map[string]*schema.Schema{}, DataSources: map[string]*schema.Schema{},
			Ephemerals: map[string]*schema.Schema{}, ListResources: map[string]*schema.Schema{}, Functions: map[string]*schema.Function{},
		}
		switch kind {
		case "resource":
			filtered.Resources[typ] = requiredOnly(ps.Resource(typ))
		case "data":
			filtered.DataSources[typ] = requiredOnly(ps.DataSource(typ))
		case "ephemeral":
			filtered.Ephemerals[typ] = requiredOnly(ps.Ephemeral(typ))
		case "discovery":
			filtered.ListResources[typ] = requiredOnly(ps.ListResource(typ))
		case "call":
			filtered.Functions[typ] = ps.Function(typ)
		}
		ps = filtered
	}
	src := schema.GenerateCUE(ps, "schema", opts)
	// Show only the definition of the requested type, dedented out of #Provider.
	text := string(src)
	def := map[string]string{"resource": "#Resource", "data": "#Data", "ephemeral": "#Ephemeral", "discovery": "#Discovery", "call": "#Function"}[kind]
	lines := strings.Split(text, "\n")
	var body []string
	in := false
	for _, l := range lines {
		// The definitions are written once, at package level, as _#Resource and
		// its kin; #Provider holds a reference to each.
		switch {
		case !in && l == "_"+def+": {":
			in = true
		case in && l == "}":
			in = false
		case in:
			body = append(body, strings.TrimPrefix(l, "\t"))
		}
	}
	if len(body) == 0 {
		return "", fmt.Errorf("could not render the definition of %s", typ)
	}
	importPath, pkgName := genPackage(source)
	if pkgName != source.Type {
		// The package name differs from the last element of the path (null is
		// package null_): the import must name it, or it does not compile.
		importPath += ":" + pkgName
	}
	text = fmt.Sprintf("// %s %s, from %s\n// Use it with:\n//\n//\timport <alias> %q\n//\n//\t<provider>: <alias>.#Provider\n//\t<name>:     <provider>.%s.%s & {...}\n//\n// The definition:\n%s\n", kind, typ, source.Display(), importPath, def, typ, strings.Join(body, "\n"))
	return text, nil
}

// requiredOnly keeps required attributes and blocks with required content.
func requiredOnly(s *schema.Schema) *schema.Schema {
	var trim func(b *schema.Block) *schema.Block
	trim = func(b *schema.Block) *schema.Block {
		out := &schema.Block{Description: b.Description}
		for _, a := range b.Attributes {
			if a.Required {
				out.Attributes = append(out.Attributes, a)
			}
		}
		for _, nb := range b.BlockTypes {
			inner := trim(nb.Block)
			if nb.MinItems > 0 || len(inner.Attributes) > 0 || len(inner.BlockTypes) > 0 {
				out.BlockTypes = append(out.BlockTypes, &schema.NestedBlock{TypeName: nb.TypeName, Block: inner, Nesting: nb.Nesting, MinItems: nb.MinItems, MaxItems: nb.MaxItems})
			}
		}
		return out
	}
	return &schema.Schema{Version: s.Version, Block: trim(s.Block)}
}

// ---------- pravo why ----------

func whyCmd(rt *runContext) *cobra.Command {
	var refresh string
	cmd := &cobra.Command{
		Use:   "why <addr> [<addr>...]",
		Short: "Explain why a plan would change, skip or replace a resource",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			mode, err := parseRefresh(refresh)
			if err != nil {
				return err
			}
			s, err := newSession(cmd.Context(), rt, sessionOptions{install: true, schemas: true, loadState: true, planning: true})
			if err != nil {
				return err
			}
			defer s.close()
			all, err := s.ws.Why(cmd.Context(), mode, args...)
			if err != nil {
				return err
			}
			if rt.flags.JSON {
				return emitJSON(all)
			}
			for _, ex := range all {
				if !ex.Found {
					rt.out.Printf("%s: %s\n", rt.out.C(ui.Bold, ex.Addr), ex.Reasons[0])
					continue
				}
				rt.out.Printf("%s: %s\n", rt.out.C(ui.Bold, ex.Addr), ex.Action)
				for _, r := range ex.Reasons {
					rt.out.Printf("  - %s\n", r)
				}
				if len(ex.Dependents) > 0 {
					rt.out.Printf("  reaches: %s\n", strings.Join(ex.Dependents, ", "))
				}
			}
			return nil
		},
	}
	addRefreshFlag(cmd, &refresh)
	addTagFlags(rt, cmd)
	return cmd
}

// ---------- pravo drift ----------

func driftCmd(rt *runContext) *cobra.Command {
	var webhook, ttlText string
	var due, makePlan, store, noWrite, strict bool
	var limit int
	cmd := &cobra.Command{
		Use:   "drift",
		Short: "Refresh every resource and report the ones that changed outside pravo",
		Args:  noArgs,
		Long: `Reads the real state of every resource, ignoring refresh ages, and
reports drift: resources whose real state differs from the state, and
resources that no longer exist. Refreshed state is written back to the
state, with a mark on every record that differs or is gone, so the next
plan, saved plan and apply act on it. A reader of a sealed state can run it
too: what it reads stays in memory, no mark is written, and only a plan stored
with --plan --store reaches the bucket. With --no-write anyone gets the same: the
report is made and the state is left as it was, with no mark written. With -webhook the report is also
POSTed as JSON, which lets a scheduler hand drift to whoever triages it.
Exit code 2 means drift was found.

With --due, drift visits every record and reads only the ones that are older
than their refresh age, the oldest first, at most --limit of them. It plans
nothing, so a scheduled run costs what it reads.

With --plan, drift also makes the plan that puts the drifted resources back as
the specification has them, and says what it would change. With --store the
plan is stored, as "pravo plan --store" does, to be reviewed, approved and
applied by its id; --ttl says how long it is kept. Drift never applies the plan.
The plan holds the pending changes of the specification too: apply it with
--only to take the drifted resources alone. With --webhook the event goes out
instead of the report: plan.stored, plan.drifted (not stored) or plan.refused
(a policy refused the plan). Exit code 2 still means drift was found.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkMarkdown(rt); err != nil {
				return err
			}
			if due && (makePlan || store) {
				return errors.New("--plan and --store do not go with --due: a plan reads every resource")
			}
			if store && !makePlan {
				return errors.New("--store applies to --plan")
			}
			ttl, err := planTTL(cmd, store, ttlText)
			if err != nil {
				return err
			}
			if limit != 0 && !due {
				return errors.New("--limit applies to --due")
			}
			if limit < 0 {
				return fmt.Errorf("--limit %d: want a number above zero", limit)
			}
			stateInMemory = noWrite
			s, err := newSession(cmd.Context(), rt, sessionOptions{install: true, schemas: true, loadState: true, planning: true})
			if err != nil {
				return err
			}
			defer s.close()
			if due {
				return driftDue(rt, cmd, s, limit, webhook)
			}
			report, planned, err := s.ws.DriftPlannedWith(cmd.Context(), liveTune(rt))
			if err != nil {
				return err
			}
			var proposal *driftProposal
			if makePlan {
				if proposal, err = proposeFix(cmd.Context(), rt, s, report, planned, store, ttl, webhook); err != nil {
					return err
				}
			} else if webhook != "" {
				if err := postJSON(cmd.Context(), webhook, report); err != nil {
					return err
				}
			}
			if err := printDrift(rt, report, proposal, noWrite); err != nil {
				return err
			}
			// Drift is something the plan acts on. A record that differs only in values the
			// specification does not set is refreshed, not drift, unless --strict asks.
			if report.NeedsAction || (strict && len(report.Differed) > 0) {
				return engine.WithCode(engine.ExitChanges, errSilent)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&strict, "strict", false, "also exit 2 when records differ only in values the specification does not set")
	cmd.Flags().StringVar(&webhook, "webhook", "", "POST the drift report as JSON to this URL")
	cmd.Flags().BoolVar(&makePlan, "plan", false, "also make the plan that puts the drifted resources back as the specification has them (it is not applied)")
	cmd.Flags().BoolVar(&store, "store", false, "with --plan: store the plan in the state, where it shows in the viewer and can be approved and applied by its id")
	cmd.Flags().StringVar(&ttlText, "ttl", "", "with --store: keep the plan this long if it is not applied (90m, 36h, 7d; the default is 7d)")
	cmd.Flags().BoolVar(&due, "due", false, "read only the records that are older than their refresh age, oldest first, and plan nothing")
	cmd.Flags().BoolVar(&noWrite, "no-write", false, "report drift and leave the state as it is: nothing refreshed is written and no mark is set")
	cmd.Flags().IntVar(&limit, "limit", 0, "with --due: read at most this many records")
	cmd.Flags().BoolVar(&rt.flags.Markdown, "markdown", false, "print the report as Markdown for an issue or a comment: names and actions, never values")
	addTagFlags(rt, cmd)
	return cmd
}

// driftDue is "pravo drift --due": the records past their refresh age are read
// and the report lists what differs.
func driftDue(rt *runContext, cmd *cobra.Command, s *session, limit int, webhook string) error {
	due, err := s.ws.DriftDue(cmd.Context(), limit)
	if err != nil {
		return err
	}
	rep := due.DueReport
	if webhook != "" {
		if err := postJSON(cmd.Context(), webhook, due); err != nil {
			return err
		}
	}
	switch {
	case rt.flags.Markdown:
		if err := emitMarkdown(report.Due(rep, dueSummary(rep))); err != nil {
			return err
		}
	case rt.flags.JSON:
		if err := emitJSON(due); err != nil {
			return err
		}
	case len(rep.Drifted) == 0:
		rt.out.Println(rt.out.C(ui.Bold+ui.Green, "No drift.") + " " + dueSummary(rep))
	default:
		rt.out.Printf("%s %d of %d %s changed outside pravo. %s\n", rt.out.C(ui.Bold+ui.Yellow, "Drift."), len(rep.Drifted), len(rep.Read), recordNoun(len(rep.Read)), dueSummary(rep))
		for _, d := range rep.Drifted {
			what := "the real state differs from the state"
			if d.Gone {
				what = "the provider no longer finds it (deleted, or changed, such as a file edited by hand)"
				if d.Note != "" {
					what += "; " + d.Note
				}
			}
			rt.out.Printf("  %s: %s\n", rt.out.C(ui.Bold, d.Addr), what)
		}
	}
	if len(rep.Drifted) > 0 {
		return engine.WithCode(engine.ExitChanges, errSilent)
	}
	return nil
}

// recordNoun is "record" for one record and "records" for any other number.
func recordNoun(n int) string {
	if n == 1 {
		return "record"
	}
	return "records"
}

// dueSummary says how many of the records a drift --due run read.
func dueSummary(rep *engine.DueReport) string {
	text := fmt.Sprintf("%d of %d %s read", len(rep.Read), rep.Records, recordNoun(rep.Records))
	switch left := rep.Due - len(rep.Read); {
	case left == 1:
		text += "; 1 more is older than its refresh age"
	case left > 1:
		text += fmt.Sprintf("; %d more are older than their refresh age", left)
	}
	return text + "."
}

// errSilent signals a non-zero exit without a message.
var errSilent = errors.New("")

// schemaTarget is one argument of "pravo schema": the type, the local name of
// its provider and, when the argument names the address of the provider, that
// address.
type schemaTarget struct {
	arg   string
	local string
	typ   string
	src   *registry.Source
	// bare is set when the provider is only the prefix of the type
	// (random_pet), which is a guess; the other forms name the provider.
	bare bool
}

// parseSchemaArgs reads the arguments of "pravo schema". A type is written
// random_pet (the provider is the prefix), random/random_pet (the local name of
// a provider of the root), hashicorp/random/random_pet or
// registry.example.com/hashicorp/random/random_pet (the address of a provider,
// which needs no specification). The forms do not mix.
func parseSchemaArgs(args []string) ([]schemaTarget, error) {
	var out []schemaTarget
	explicit := 0
	for _, arg := range args {
		t := schemaTarget{arg: arg, local: arg, typ: arg}
		parts := strings.Split(arg, "/")
		switch {
		case len(parts) == 3 || (len(parts) == 4 && strings.Contains(parts[0], ".")):
			src, err := registry.ParseSource(strings.Join(parts[:len(parts)-1], "/"))
			if err != nil {
				return nil, err
			}
			t.typ, t.src, t.local = parts[len(parts)-1], &src, src.Type
			explicit++
		case len(parts) == 2:
			t.local, t.typ = parts[0], parts[1]
		case len(parts) == 1:
			if i := strings.IndexByte(arg, '_'); i > 0 {
				t.local = arg[:i]
				t.bare = true
			}
		default:
			return nil, fmt.Errorf("%q is not a type: write random_pet, random/random_pet or hashicorp/random/random_pet", arg)
		}
		out = append(out, t)
	}
	if explicit != 0 && explicit != len(out) {
		return nil, errors.New("name every type the same way: either each with the address of its provider (hashicorp/random/random_pet), or none")
	}
	// Two providers with one type name need distinct local names.
	seen := map[string]string{}
	for i := range out {
		if out[i].src == nil {
			continue
		}
		if prev, ok := seen[out[i].local]; ok && prev != out[i].src.String() {
			out[i].local = out[i].src.Namespace + "_" + out[i].src.Type
		}
		seen[out[i].local] = out[i].src.String()
	}
	return out, nil
}

// checkPrefix refuses a type written with the prefix alone (random_pet) when
// more than one provider of the specification has that name as its type: the
// prefix would pick one of them without saying so.
func checkPrefix(t schemaTarget, sources []registry.Source) error {
	var same []string
	for _, src := range sources {
		if src.Type == t.local {
			same = append(same, src.Display())
		}
	}
	if len(same) < 2 {
		return nil
	}
	sort.Strings(same)
	return fmt.Errorf("%s is ambiguous: %d providers are named %q (%s); name the one you mean, as in %s/%s", t.arg, len(same), t.local, strings.Join(same, ", "), same[0], t.typ)
}

// rootlessSession installs and starts the providers that the targets name, in
// a root that is a temporary directory: nothing is written to the working
// directory, and no specification is read.
func rootlessSession(ctx context.Context, rt *runContext, targets []schemaTarget) (*session, func(), error) {
	dir, err := os.MkdirTemp("", "pravo-schema-")
	if err != nil {
		return nil, nil, err
	}
	root := &config.Root{Dir: dir, Providers: map[string]*config.ProviderReq{}}
	for _, t := range targets {
		root.Providers[t.local] = &config.ProviderReq{LocalName: t.local, Source: *t.src, Implied: true, Protocol: config.ProtocolTfplugin}
	}
	s, err := newSession(ctx, rt, sessionOptions{install: true, root: root})
	if err != nil {
		os.RemoveAll(dir)
		return nil, nil, err
	}
	return s, func() { s.close(); os.RemoveAll(dir) }, nil
}

// printDrift prints the report of a drift run, and the plan that was made for it: as
// Markdown, as one JSON document, or for a terminal.
func printDrift(rt *runContext, rep *pravo.DriftReport, proposal *driftProposal, noWrite bool) error {
	switch {
	case rt.flags.Markdown:
		return emitMarkdown(driftReport(rep, proposal))
	case rt.flags.JSON && proposal != nil:
		return emitJSON(proposal)
	case rt.flags.JSON:
		return emitJSON(rep)
	case len(rep.Drifted) == 0:
		rt.out.Println(rt.out.C(ui.Bold+ui.Green, "No drift.") + fmt.Sprintf(" %d resources refreshed; %s", rep.Refreshed, noDriftTail(rep)))
		printDiffered(rt, rep, noWrite)
	default:
		rt.out.Printf("%s %d of %d resources changed outside pravo:\n", rt.out.C(ui.Bold+ui.Yellow, "Drift."), len(rep.Drifted), rep.Refreshed)
		printDrifted(rt, rep.Drifted, proposal == nil)
		printDiffered(rt, rep, noWrite)
		if proposal == nil && noWrite {
			rt.out.Println("Nothing was marked (--no-write), so pravo plan does not show these; run pravo drift without --no-write to mark them first.")
		} else if proposal == nil {
			rt.out.Println("Run pravo plan to see what puts them back, or pravo apply to do it.")
		}
	}
	if proposal != nil {
		proposal.print(rt)
	}
	return nil
}

// printDrifted prints the resources that changed outside pravo as the rows of a plan: what the
// plan does to put each back, and what it found, then the reasons under the table.
func printDrifted(rt *runContext, items []pravo.DriftItem, blank bool) {
	rows := make([]ui.Row, 0, len(items))
	for _, d := range items {
		action := d.Action
		if d.Note != "" && d.Gone {
			action = "rewrite" // the file exists with other content: the plan writes it again
		}
		sym, color := "~", ui.Yellow
		switch d.Action {
		case "create":
			sym, color = "+", ui.Green
		case "replace":
			sym = "±"
		case "delete":
			sym, color = "-", ui.Red
		}
		found := "differs in " + pathsText(d.Paths)
		if len(d.Paths) == 0 {
			found = ""
		}
		switch {
		case d.Gone && d.Note != "":
			found = d.Note
		case d.Gone:
			found = "gone"
		}
		rows = append(rows, ui.Row{Sym: sym, Color: color, Addr: d.Addr, Type: d.Type, Verb: action, Why: found})
	}
	rt.out.Println()
	rt.out.Rows(rows)
	for _, d := range items {
		var why []string
		for _, r := range d.Reasons {
			// what the row says already
			if !strings.HasPrefix(r, "refresh found the real state differs") {
				why = append(why, r)
			}
		}
		if len(why) == 0 {
			continue
		}
		rt.out.Printf("\n  %s\n", rt.out.C(ui.Bold, d.Addr))
		for _, r := range why {
			rt.out.Printf("    %s\n", rt.out.C(ui.Dim, r))
		}
	}
	if blank {
		rt.out.Println()
	}
}

// noDriftTail is what a run without drift says after its headline: the records that
// differed in values the specification does not set, and the pending changes.
func noDriftTail(rep *pravo.DriftReport) string {
	text := plural(rep.Pending, "pending change", "pending changes") + " from the specification."
	if n := len(rep.Differed); n > 0 {
		text = plural(n, "record", "records") + " differed only in values the specification does not set; " + text
	}
	return text
}

// printDiffered lists the records that differ only in values the specification does
// not set, with the attributes, and says what became of them.
func printDiffered(rt *runContext, rep *pravo.DriftReport, noWrite bool) {
	if len(rep.Differed) == 0 {
		return
	}
	left := "the state now holds what was found and nothing needs to change"
	if noWrite {
		left = "the record was left as it was (--no-write) and nothing needs to change"
	}
	rt.out.Printf("%s differed only in values the specification does not set, which is not drift; %s:\n", plural(len(rep.Differed), "record", "records"), left)
	for _, d := range rep.Differed {
		rt.out.Printf("  %s: %s\n", rt.out.C(ui.Bold, d.Addr), pathsText(d.Paths))
	}
}

// pathsText names the attributes that differ, the first few and how many more.
func pathsText(paths []string) string {
	const shown = 6
	if len(paths) == 0 {
		return "values the specification does not set"
	}
	if len(paths) <= shown {
		return strings.Join(paths, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(paths[:shown], ", "), len(paths)-shown)
}
