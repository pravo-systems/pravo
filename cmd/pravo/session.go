package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cuelang.org/go/cue"
	"go.opentelemetry.io/otel/attribute"

	"github.com/pravo-systems/pravo/internal/config"
	"github.com/pravo-systems/pravo/internal/engine"
	"github.com/pravo-systems/pravo/internal/plog"
	"github.com/pravo-systems/pravo/internal/protect"
	"github.com/pravo-systems/pravo/internal/registry"
	"github.com/pravo-systems/pravo/internal/schema"
	"github.com/pravo-systems/pravo/internal/state"
	"github.com/pravo-systems/pravo/internal/telemetry"
	"github.com/pravo-systems/pravo/pravo"
)

// session bundles everything a command needs after loading the root. It is a
// pravo.Workspace with the parts of it that the commands use by name.
type session struct {
	ws        *pravo.Workspace
	root      *config.Root
	reg       *registry.Client
	providers *engine.Providers
	lock      *engine.Lock
	schemas   map[string]*schema.ProviderSchema
	value     cue.Value
	state     *state.Store
	// envs holds the settings of the environments of the root once they are read.
	envs *environmentsOf
}

type sessionOptions struct {
	// install allows downloading providers that are missing.
	install bool
	// upgrade ignores the lock file when choosing versions.
	upgrade bool
	// schemas fetches schemas and unifies them into the configuration.
	schemas bool
	// loadState reads the state file.
	loadState bool
	// readOnlyState reads the state without creating or changing it: a
	// location that holds none is read as an empty state. For the commands that
	// only look.
	readOnlyState bool
	// planning opens the state as openStateForPlan does: a reader of a repository with
	// roles works on it in memory.
	planning bool
	// regenerates is set by the commands that write the generated provider
	// packages in this run, which therefore do not warn that they are old.
	regenerates bool
	// lazyState loads the configuration without requiring $settings.state to be readable: for
	// a command that never opens the state.
	lazyState bool
	// direct reads providers from their sources, whatever mirror is set: for a command that
	// records what a source states.
	direct bool
	// root, when set, is used instead of loading the configuration.
	root *config.Root
	// relockModules accepts changed module content (pravo init).
	relockModules bool
	// write is set by a command that applies: the run is in write mode, the specification reads
	// $mode as "write" and a provider may be asked to change an object. The others run in read mode.
	write bool
	// editsRecords is set by a command that changes the records outside a plan and an apply
	// (import, discover): it refuses a state that serves another environment, as openStateEdit does.
	editsRecords bool
}

// loadRoot loads and evaluates the specification in the working directory. An
// error from loading or evaluating it exits with ExitInvalid, in every
// command.
func loadRoot(rt *runContext) (*config.Root, error) { return loadRootWith(rt, false) }

// loadRootWith is loadRoot; lazyState is for a command that never opens the state (see
// config.LoadOptions.LazyState).
func loadRootWith(rt *runContext, lazyState bool) (*config.Root, error) {
	ctx, end := setupSpan("load specification")
	root, err := config.Load(".", config.LoadOptions{Tags: rt.flags.Tags, SysTags: rt.flags.SysTags, Context: ctx, Env: environment(), LazyState: lazyState, Mode: config.ModeRead})
	end(err)
	if err != nil {
		return nil, engine.WithCode(engine.ExitInvalid, err)
	}
	return root, nil
}

// setupSpan starts the span of a stage of readying a command, under the
// command's span.
func setupSpan(name string, attrs ...attribute.KeyValue) (context.Context, func(error)) {
	return telemetry.Span(commandContext(), "setup "+name, attrs...)
}

func newSession(ctx context.Context, rt *runContext, opts sessionOptions) (*session, error) {
	mode := pravo.StateNone
	switch {
	case opts.loadState && opts.readOnlyState:
		mode = pravo.StateRead
	case opts.loadState:
		mode = pravo.StateWrite
	}
	runEnv := environment()
	if opts.direct {
		runEnv = runEnv.Without(registry.MirrorVar)
	}
	var s *session
	ws, err := pravo.Open(ctx, pravo.Config{
		EngineDefaults: func(o *engine.Options) {
			if s != nil {
				s.readersInto(rt, o)
			}
		},
		Mode: runMode(opts.write),
		Tags: rt.flags.Tags, SysTags: rt.flags.SysTags, Env: runEnv, Root: opts.root,
		LazyState: opts.lazyState, Install: opts.install, CompareInstalled: opts.regenerates, Upgrade: opts.upgrade, Schemas: opts.schemas, State: mode, RelockModules: opts.relockModules,
		Actor: rt.flags.Actor, Reason: rt.flags.Reason, Args: os.Args[1:],
		OpenState: func(ctx context.Context, root *config.Root, mode pravo.StateMode) (*state.Store, error) {
			if mode == pravo.StateRead {
				return openStateValues(ctx, rt, root)
			}
			var st *state.Store
			var err error
			if opts.planning {
				st, err = openStateForPlan(ctx, rt, root)
			} else {
				st, err = openState(ctx, rt, root)
			}
			if err != nil {
				return nil, err
			}
			// A command that plans or applies reads the records and writes them again, and
			// a writer would give a record that a reader sealed the signature of its own
			// transaction. The state commands do not come through here: they are how a
			// record like that is removed.
			if err := checkBoundRecords(rt, root, st); err != nil {
				st.Close()
				return nil, err
			}
			if opts.editsRecords {
				if err := refuseOtherEnvironment(ctx, rt, root, st); err != nil {
					st.Close()
					return nil, err
				}
			}
			return st, nil
		},
		// Looked for only when remote_outputs meets a sealed state, so that a command
		// that never needs a key never asks for a passphrase.
		// The readers of the other state are given: with several identity files and
		// none named like the user, the one whose reader key has a lock in it is
		// chosen, as it is for the state of this root.
		Identity: func(readers []protect.ReaderPublic) (*protect.Identity, error) {
			return resolveIdentity(identityOptions{Name: rt.flags.Identity, Prompt: identityPrompt, Readers: readers})
		},
		Log:      func(msg string) { rt.say("%s", msg) },
		Progress: rt.say,
		Event:    func(ev engine.Event) { rt.event(ev) },
	})
	if err != nil {
		return nil, err
	}
	s = &session{ws: ws, root: ws.Root(), reg: ws.Registry(), providers: ws.Providers(), lock: ws.Lock(), schemas: ws.Schemas(), state: ws.State()}
	if opts.schemas {
		s.value = s.root.Value
	}
	if !opts.regenerates {
		s.warnStaleSchemas(rt)
	}
	return s, nil
}

func (s *session) close() {
	if s == nil {
		return
	}
	s.ws.Close()
}

func (s *session) engine(rt *runContext, opts engine.Options) *engine.Engine {
	opts.Actor, opts.Reason = rt.flags.Actor, rt.flags.Reason
	s.readersInto(rt, &opts)
	if opts.Memo == nil {
		opts.Memo = planMemo(environment(), s.root)
	}
	if opts.Event == nil {
		switch {
		case streamEvents:
			showEvents(rt, &opts)
		case livePlan && !rt.flags.JSON:
			if v := liveView(rt); v != nil {
				opts.Event, opts.Progress = v.Handle, v.Log
			}
		}
	}
	return s.ws.Engine(opts)
}

// planEngine is engine for a command that only plans: on a terminal the plan is drawn as it runs.
func (s *session) planEngine(rt *runContext, opts engine.Options) *engine.Engine {
	livePlan = true
	return s.engine(rt, opts)
}

// readersInto gives the options the readers that judge signatures, and the vouched
// transactions of the roles in the state.
func (s *session) readersInto(rt *runContext, opts *engine.Options) {
	rf := readersOf(rt, s.root)
	// The roles that decide are those in the state when the readers file pins them. A chain
	// that does not verify was refused when the state was opened.
	if eff, rs, err := rf.withRoles(s.state); err == nil {
		rf = eff
		opts.Vouched, opts.StrictKeys = rs.Vouched, rs.Source == "state"
		if rs.Source == "state" {
			opts.RolesPin = rf.Pin
		}
	}
	opts.Readers = rf.Readers
	if rf.Found {
		opts.ReadersFile = rf.shown()
	}
	if s.root.Environment != "" && opts.UpstreamReaders == nil {
		if s.envs == nil {
			s.envs = &environmentsOf{root: s.root}
		}
		opts.UpstreamReaders = func(env string) (engine.Judges, error) { return s.envs.readers(rt, env) }
	}
}

// openState opens the configured state backend.
func openState(ctx context.Context, rt *runContext, root *config.Root) (*state.Store, error) {
	return openStateStore(ctx, rt, root)
}

// openStateEdit opens the state for a command that changes its records outside a plan and an
// apply (state rm, import, secret set, unlock, a plan approval): a state whose record serves
// another environment than the one the specification was loaded for is refused, as a plan and
// an apply refuse it. Every such command opens the state here, so none leaves the check out.
func openStateEdit(ctx context.Context, rt *runContext, root *config.Root) (*state.Store, error) {
	st, err := openState(ctx, rt, root)
	if err != nil {
		return nil, err
	}
	if err := refuseOtherEnvironment(ctx, rt, root, st); err != nil {
		st.Close()
		return nil, err
	}
	return st, nil
}

// openStateStore opens the state of the root for a command that writes it. A
// sealed state needs the identity of a reader and a readers file that matches
// the state.
func openStateStore(ctx context.Context, rt *runContext, root *config.Root) (*state.Store, error) {
	st, _, err := openStateAs(ctx, rt, root, true, false, false)
	return st, err
}

// openStateForPlan opens the state for a command that plans. A key that may change the
// state opens it as openState does. A reader gets the same state with its writes held
// in memory: the plan refreshes what it reads and leaves the bucket as it found it, and
// only a stored plan is written. See Role in internal/protect.
func openStateForPlan(ctx context.Context, rt *runContext, root *config.Root) (*state.Store, error) {
	st, _, err := openStateAs(ctx, rt, root, true, false, true)
	return st, err
}

// stateInMemory is set by --no-write: the command works on the state with its writes
// held in memory, as a reader's plan does, and leaves the bucket as it found it.
var stateInMemory bool

// openStateAs opens the state, to write it or not. A state that is sealed is
// opened with the identity of the user, which is looked for only then, so that
// a state that is not sealed never asks for a passphrase. Without a usable
// identity the store is locked: it lists addresses and revisions and returns no
// value, and why says why there is no identity (nil when there is one). A
// command that needs values gets the refusal of a store that is not read, unless
// allowLocked is set. A command that writes also needs a readers
// file that matches the state; one that reads only warns.
func openStateAs(ctx context.Context, rt *runContext, root *config.Root, write, allowLocked, planning bool) (st *state.Store, why *noKey, err error) {
	// A sealed state is opened once: the store asks which identity to open it with when
	// it has read meta.json, and the answer, or why there is none, is kept here.
	var (
		chosen  *protect.Identity
		idErr   error
		choseID bool
	)
	open := func(id *protect.Identity, overlay bool) (*state.Store, error) {
		so := pravo.StoreOptions{
			Write: write, Overlay: overlay || stateInMemory, Identity: id, Env: environment(),
			CheckConditions: func(ctx context.Context, b state.Backend) error { return checkStoreConditions(ctx, root, b) },
			Warn:            func(msg string) { rt.out.Warning(msg) },
		}
		if id == nil {
			so.Choose = func(readers []pravo.ReaderPublic) (*protect.Identity, error) {
				choseID = true
				chosen, idErr = resolveIdentity(identityOptions{Name: rt.flags.Identity, Prompt: identityPrompt, Readers: readers})
				return chosen, idErr
			}
		}
		// The end of a transaction that could not be signed is shown, not failed on.
		return pravo.OpenStore(ctx, root, so)
	}
	// A repository that lists readers expects a sealed state, and a state that does
	// not exist yet is not one. Whether it exists is looked at before the open, which
	// would make it, in format 1.
	missing, overlay := false, false
	if rf := readersOf(rt, root); rf.Found && stateMissing(ctx, root) {
		problem := missingStateProblemOf(ctx, rt, root, rf)
		if write {
			return nil, nil, engine.WithCode(engine.ExitRefused, errors.New(problem))
		}
		fmt.Fprintln(stderr(), "Warning: "+problem)
		missing = true
	}
	if st, err = open(nil, false); err != nil {
		return nil, nil, err
	}
	if missing {
		return st, nil, nil // an empty state, read and not created
	}
	if !choseID && !st.Locked() {
		return st, nil, checkReadersFile(rt, root, st, write)
	}
	// The state is sealed.
	id := chosen
	if choseID && idErr == nil && !st.Locked() {
		// A reader who plans works on the state in memory.
		if msg, _ := roleProblem(readersOf(rt, root), st, pravo.RoleWriter, ""); write && planning && msg != "" {
			st.Close()
			if st, err = open(id, true); err != nil {
				return nil, nil, err
			}
			overlay = true
		}
	}
	if st.Locked() {
		why = &noKey{id: id, err: idErr}
		if !allowLocked {
			return nil, why, engine.WithCode(engine.ExitRefused, why.error(rt, root))
		}
		if idErr != nil && !errors.Is(idErr, errNoIdentity) {
			fmt.Fprintln(stderr(), "Warning: "+idErr.Error())
		}
	}
	if write && !st.Locked() {
		bindRecordsOf(rt, root, st)
	}
	return st, why, checkReadersFile(rt, root, st, write && !st.Locked() && !overlay)
}

// bindRecordsOf makes a command that writes without an engine (state mv, import) sign the
// records it writes into a state with roles, as the engine does: otherwise protect status
// takes them for records from before the roles.
func bindRecordsOf(rt *runContext, root *config.Root, st *state.Store) {
	if eff, _, err := readersOf(rt, root).withRoles(st); err == nil {
		st.BindRecords(pravo.RolesOn(eff.Readers))
	}
}

// stateMissing reports whether the state of the root does not exist yet: its
// backend holds no meta.json. Nothing is created. A backend that cannot be read
// is not reported as missing; the open says why.
func stateMissing(ctx context.Context, root *config.Root) bool {
	b := stateBackendIfAny(ctx, root)
	if b == nil {
		return false
	}
	_, err := b.Get(ctx, metaKey)
	return errors.Is(err, state.ErrNotFound)
}

// stateBackendIfAny opens the backend of the root for reading, or returns nil
// when it cannot be opened (a state file, a bucket that cannot be reached): the
// open says why.
func stateBackendIfAny(ctx context.Context, root *config.Root) state.Backend {
	if root.State.Remote() {
		b, err := lookBackend(ctx, root)
		if err != nil {
			return nil
		}
		return b
	}
	path := root.StateFile()
	if fi, err := os.Stat(path); err == nil && !fi.IsDir() {
		return nil // a file: the open says so
	}
	return &state.LocalBackend{Dir: path}
}

// stateLost reports whether meta.json is missing from a backend that still holds
// records, transactions or resources: the state existed, and was damaged or
// partly deleted. Sealing again would write a new data key and make those
// records unreadable.
func stateLost(ctx context.Context, b state.Backend) bool {
	if b == nil {
		return false
	}
	if _, err := b.Get(ctx, metaKey); !errors.Is(err, state.ErrNotFound) {
		return false
	}
	for _, prefix := range []string{"rec/", "txn/", "resources/"} {
		if keys, err := b.List(ctx, prefix); err == nil && len(keys) > 0 {
			return true
		}
	}
	return false
}

// noKey says why a sealed state could not be opened: there is no identity, it
// cannot be opened, or it is not a reader.
type noKey struct {
	id  *protect.Identity
	err error
}

func (k *noKey) error(rt *runContext, root *config.Root) error {
	return notReaderError(readersOf(rt, root), k.id, k.err)
}

// remoteBackend opens the bucket or the server that the root keeps its state on.
func remoteBackend(ctx context.Context, root *config.Root) (state.Backend, error) {
	return pravo.RemoteBackend(ctx, root, environment())
}

// lookBackend is remoteBackend for a command that only looks at the state: see pravo.LookBackend.
func lookBackend(ctx context.Context, root *config.Root) (state.Backend, error) {
	return pravo.LookBackend(ctx, root, environment())
}

// openStateReadOnly opens the state for a command that only looks at it. A
// state that does not exist yet is read as an empty one, and nothing is
// created: opening a store otherwise makes the directory and writes its
// metadata. A sealed state that cannot be opened with an identity is returned
// locked (see state.Store.Locked); commands that need values check for that.
func openStateReadOnly(ctx context.Context, rt *runContext, root *config.Root) (*state.Store, error) {
	st, _, err := openStateReadOnlyWhy(ctx, rt, root)
	return st, err
}

func openStateReadOnlyWhy(ctx context.Context, rt *runContext, root *config.Root) (*state.Store, *noKey, error) {
	began := time.Now()
	st, why, err := openStateAs(ctx, rt, root, false, true, false)
	if err == nil {
		plog.Debug(ctx, "state opened for reading", "backend", pravo.BackendName(root.State.Backend), "location", st.Dir(), "nodes", st.Len(), "took", plog.Took(began))
	}
	return st, why, err
}

// openStateValues is openStateReadOnly for a command that prints values: a
// locked store is refused.
func openStateValues(ctx context.Context, rt *runContext, root *config.Root) (*state.Store, error) {
	st, why, err := openStateReadOnlyWhy(ctx, rt, root)
	if err != nil {
		return nil, err
	}
	if st.Locked() {
		return nil, engine.WithCode(engine.ExitRefused, why.error(rt, root))
	}
	return st, nil
}

const metaKey = "meta.json"

// parseRefresh maps the -refresh flag to a mode.
func parseRefresh(v string) (engine.RefreshMode, error) { return pravo.ParseRefresh(v) }

// genPackageDir returns the import path and directory for a provider's
// generated CUE package.
func genPackage(src registry.Source) (importPath, pkgName string) {
	parts := []string{"pravo.dev", "providers"}
	switch {
	case src.OCI:
		parts = append(parts, "oci", strings.ReplaceAll(src.Host, ":", "_"))
	case src.Host != registry.DefaultHost:
		parts = append(parts, strings.ReplaceAll(src.Host, ":", "_"))
	}
	parts = append(parts, src.Namespace, src.Type)
	pkgName = strings.NewReplacer("-", "_", ".", "_").Replace(src.Type)
	switch pkgName {
	case "null", "true", "false", "package", "import", "for", "in", "if", "let":
		pkgName += "_"
	}
	if pkgName[0] >= '0' && pkgName[0] <= '9' {
		pkgName = "p" + pkgName
	}
	return strings.Join(parts, "/"), pkgName
}

// writeGenerated writes the generated CUE packages under cue.mod/gen: one
// per provider, holding every definition the provider offers, and
// pravo.dev/pravo with the settings schema. Specifications import them.
func (s *session) writeGenerated(rt *runContext, verbose bool) error {
	root := s.root
	modDir, ok := root.ModuleDir()
	if !ok {
		if err := os.MkdirAll(modDir, 0o755); err != nil {
			return err
		}
		name := moduleSegment(filepath.Base(root.Dir))
		content := fmt.Sprintf("module: %q\nlanguage: version: \"v0.14.0\"\n", "pravo.local/"+name)
		if _, err := pravo.WriteIfChanged(filepath.Join(modDir, "module.cue"), []byte(content)); err != nil {
			return err
		}
		rt.say("Created %s", filepath.Join("cue.mod", "module.cue"))
		root.ModRoot = root.Dir
	} else if root.SharedModule() && verbose {
		rel, _ := filepath.Rel(root.Dir, root.ModRoot)
		rt.say("Using the module at %s", rel)
	}
	locals := make([]string, 0, len(s.schemas))
	for l := range s.schemas {
		locals = append(locals, l)
	}
	sortStrings(locals)
	for _, local := range locals {
		rp := s.providers.Resolved[local]
		ps := s.schemas[local]
		importPath, pkgName := genPackage(rp.Req.Source)
		opts := schema.GenOptions{Header: fmt.Sprintf("Provider %s v%s", rp.Req.Source.String(), rp.Version), Source: rp.Req.Source.String()}
		dir := filepath.Join(modDir, "gen", filepath.FromSlash(importPath))
		rt.event(engine.Event{Kind: "init", Addr: local, Phase: "stage", Message: "generating", View: true})
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		// A type that cannot be read from the cache must stop the command, not
		// leave a package without it that every later command is checked against.
		if err := ps.Materialize(); err != nil {
			return fmt.Errorf("provider %s: %w", local, err)
		}
		changed, err := pravo.WriteIfChanged(filepath.Join(dir, pkgName+"_gen.cue"), schema.GenerateCUE(ps, pkgName, opts))
		if err != nil {
			return err
		}
		if rt.live != nil {
			// the block says it: a line for the provider, with what was made of it
			rt.event(engine.Event{Kind: "init", Addr: local, Phase: "done", View: true,
				Message: fmt.Sprintf("%s v%s · %s", rp.Req.Source.Display(), rp.Version, plural(len(ps.SortedResourceNames()), "resource type", "resource types"))})
		} else if verbose {
			verb := "Generated"
			if !changed {
				verb = "Up to date"
			}
			rt.out.Printf("%s %s (%d resource types, %d data sources, %d ephemeral, %d functions)\n", verb, filepath.Join("cue.mod", "gen", filepath.FromSlash(importPath)), len(ps.SortedResourceNames()), len(ps.SortedDataSourceNames()), len(ps.SortedEphemeralNames()), len(ps.SortedFunctionNames()))
		}
	}
	pdir := filepath.Join(modDir, "gen", "pravo.dev", "pravo")
	if err := os.MkdirAll(pdir, 0o755); err != nil {
		return err
	}
	_, err := pravo.WriteIfChanged(filepath.Join(pdir, "settings_gen.cue"), []byte(schema.SettingsPackage))
	return err
}

// warnStaleSchemas tells the user when a generated provider package was made
// from a different provider version than the one now selected: the
// definitions a specification is checked against would be out of date.
func (s *session) warnStaleSchemas(rt *runContext) {
	modDir, ok := s.root.ModuleDir()
	if !ok {
		return
	}
	for local, rp := range s.providers.Resolved {
		if rp.Path == "(replay)" || rp.Version == "" {
			continue
		}
		importPath, pkgName := genPackage(rp.Req.Source)
		b, err := os.ReadFile(filepath.Join(modDir, "gen", filepath.FromSlash(importPath), pkgName+"_gen.cue"))
		if err != nil {
			continue
		}
		first, _, _ := strings.Cut(string(b), "\n")
		want := fmt.Sprintf("// Provider %s v%s", rp.Req.Source.String(), rp.Version)
		if first != want {
			rt.out.Warning(fmt.Sprintf("the generated schema for provider %s was made from a different version than the selected v%s; run \"pravo init\" to refresh it", local, rp.Version))
		}
	}
}

// checkBoundRecords refuses a sealed state, in a repository whose readers file gives roles,
// that holds a record which no verified transaction of a writer names (see
// state.Store.VerifyRecords). It checks every record, reading each transaction once.
func checkBoundRecords(rt *runContext, root *config.Root, st *state.Store) error {
	rf := readersOf(rt, root)
	if !rf.Found || rf.Err != nil || st.Locked() || !isSealed(st.Protection()) {
		return nil
	}
	rf, rs, err := rf.withRoles(st)
	if err != nil {
		return engine.WithCode(engine.ExitUntrusted, fmt.Errorf("%s", printable(err.Error())))
	}
	if !pravo.RolesOn(rf.Readers) {
		return nil
	}
	var addrs []string
	for _, r := range st.List() {
		addrs = append(addrs, r.Address())
	}
	v := st.CheckRecordsWith(recordRules(rf.Readers, rs), addrs...)
	if len(v.Problems) == 0 {
		return nil
	}
	var lines []string
	for i, p := range v.Problems {
		if i == 3 {
			lines = append(lines, fmt.Sprintf("and %d more", len(v.Problems)-3))
			break
		}
		lines = append(lines, printable(p.Addr)+": "+printable(p.Why))
	}
	if state.AllEndUnsigned(v.Problems) {
		return engine.WithCode(engine.ExitUntrusted, fmt.Errorf("%w: %s written by a run whose end is not signed:\n%s\nNothing binds them to it. An admin who has looked at the transaction (pravo state log) vouches for it with pravo protect roles --adopt-unsigned.", state.ErrUntrusted, plural(len(v.Problems), "record", "records"), strings.Join(lines, "\n")))
	}
	return engine.WithCode(engine.ExitUntrusted, fmt.Errorf("%w: %s that no transaction of a writer accounts for (someone who holds the data key may have sealed them):\n%s\nSee pravo protect status. If the transaction was running or was killed when the roles changed, make its key a writer again and store the roles with pravo protect roles; if it was killed, also run pravo apply --refresh=all as a writer or admin (add --allow-create ADDR for a node whose create was stopped), so that a current transaction writes the records again; then demote the key again. Remove a record with pravo state rm only when its object is gone, or restore it from a version of the bucket.", state.ErrUntrusted, plural(len(v.Problems), "record", "records"), strings.Join(lines, "\n")))
}

// recordRules are the rules for the signers of the transactions that wrote records: the keys
// of the roles, the keys that left, and, when the roles are pinned in the state, a refusal of
// any other key.
func recordRules(readers []pravo.Reader, rs pravo.RolesStatus) state.RecordRules {
	return state.RecordRules{Readers: readers, Vouched: rs.Vouched, Strict: rs.Source == "state"}
}

// moduleSegment turns the name of a folder into the last element of a module path, which holds
// lowercase ASCII letters and digits, and dots and dashes between them: any other character becomes a
// dash, and a run of separators becomes one dash, or one dot when that is all it was.
func moduleSegment(dir string) string {
	var b strings.Builder
	run := ""
	flush := func() {
		switch run {
		case "":
		case ".":
			b.WriteByte('.')
		default:
			b.WriteByte('-')
		}
		run = ""
	}
	for _, r := range strings.ToLower(dir) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			flush()
			b.WriteRune(r)
		case r == '.':
			run += "."
		default:
			run += "-"
		}
	}
	flush()
	name := strings.Trim(b.String(), "-.")
	if name == "" {
		return "project"
	}
	return name
}

// runMode is the mode of a run: write for a command that applies, read for the others.
func runMode(write bool) pravo.Mode {
	if write {
		return pravo.ModeWrite
	}
	return pravo.ModeRead
}
