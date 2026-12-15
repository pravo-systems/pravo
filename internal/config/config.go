// Package config loads a pravo root (a CUE package directory) and extracts
// the declarations the engine works with.
package config

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/ast"
	"cuelang.org/go/cue/cuecontext"
	cueerrors "cuelang.org/go/cue/errors"
	"cuelang.org/go/cue/load"

	"github.com/pravo-systems/pravo/internal/env"
	"github.com/pravo-systems/pravo/internal/registry"
	"github.com/pravo-systems/pravo/internal/telemetry"
)

// refreshAge matches the values of $settings.refresh and $lifecycle.refresh.
var refreshAge = regexp.MustCompile(`^(always|never|[0-9]+(ms|s|m|h|d))$`)

// DefaultStatePath is the state directory when $settings.state.path is unset.
const DefaultStatePath = "pravo.state"

// ProviderReq is a provider requirement: the version and source of the provider structs of one source.
type ProviderReq struct {
	LocalName string
	Source    registry.Source
	// Protocol is how pravo talks to the provider: ProtocolTfplugin (the
	// default: an installed binary started by pravo) or ProtocolReattach
	// (an already running provider at Address).
	Protocol string
	// Address is where a reattached provider listens: unix:///path or tcp://127.0.0.1:port.
	Address string
	// Version is a constraint string; empty means any version.
	Version string
	// Path is a development override pointing at a binary or a directory.
	Path string
	// Implied is set when the requirement was derived from a resource type.
	Implied bool
	// Was lists the addresses this provider had before ($from).
	Was []registry.Source
}

// Provider protocols. The plugin protocol (OpenTofu's, versions 5 and 6) is
// the only one pravo speaks today; the field exists so that others can be
// added without changing the specification, the state or the lock file.
const (
	ProtocolTfplugin = "tfplugin"
	ProtocolReattach = "tfplugin+reattach"
)

// Protocols lists the supported provider protocols.
var Protocols = []string{ProtocolTfplugin, ProtocolReattach}

// Resource is a managed resource, data source, ephemeral resource or
// provider function call: any struct in the specification that carries the
// identity fields of a generated definition ($kind, $type and $source).
type Resource struct {
	Mode string // "managed", "data", "ephemeral", "call" or "builtin"
	Type string
	// Builtin marks a resource that pravo runs itself, with no provider:
	// pravo.#Env.
	Builtin bool
	// Remote is the state location read by a pravo.#RemoteOutputs.
	Remote *RemoteState
	// Name is the last label of the path, for display.
	Name string
	// Path is where the struct sits in the specification.
	Path cue.Path
	// ProviderKey is the provider configuration key: "aws" or "aws.west".
	ProviderKey string
	// RefreshPinned reports that the body sets $lifecycle.refresh: the resource
	// has a refresh age of its own, which holds whether or not a plan reaches it.
	RefreshPinned bool

	// addr is Path as text, set when the resource is found: the address is read
	// on every step of a run, and building it from the path each time adds up
	// over an estate.
	addr string
}

// Address is the resource's CUE path, such as "api.config".
func (r *Resource) Address() string {
	if r.addr != "" {
		return r.addr
	}
	return r.Path.String()
}

// LocalProvider returns the provider local name without alias.
func (r *Resource) LocalProvider() string { return LocalName(r.ProviderKey) }

// LocalName strips an alias from a provider key.
func LocalName(key string) string {
	if i := strings.IndexByte(key, '.'); i >= 0 {
		return key[:i]
	}
	return key
}

// Root is a loaded configuration.
type Root struct {
	// Mode is the mode the root was loaded for; UsesMode says that the specification
	// refers to $mode, so that its provider configuration may differ between modes.
	Mode     Mode
	UsesMode bool
	// ModRoot is the directory holding cue.mod: the root itself, or an
	// ancestor when several roots share one module. "" when there is none.
	ModRoot string
	// Sources lists every file loaded for the root, including shared
	// packages, generated provider packages and dependency modules.
	Sources []string
	// Modules are the dependency modules that took part, with versions and
	// content hashes.
	Modules []ModuleUse
	// Pruned says that the generated provider packages were loaded without the
	// types that the specification does not use; see prune.go.
	Pruned  bool
	Dir     string
	PkgName string
	Ctx     *cue.Context
	Value   cue.Value
	// found holds the value of every declaration that discovery registered, by path.
	found     map[string]cue.Value
	Providers map[string]*ProviderReq
	StatePath string
	// State holds the remote state settings when $settings.state.backend is set.
	State StateConfig
	// StateErr is why $settings.state could not be read, when the root was loaded with
	// LazyState. State and StatePath hold their defaults then. Nil otherwise.
	StateErr error
	// AccessDir is $settings.access.dir: the directory of the readers file of this
	// root's state, as written (relative to Dir unless absolute). Empty when unset.
	AccessDir string
	// Environments are the rows of $environments, in the order of the promotion flow (see
	// environments.go). Nil for a specification that declares none.
	Environments []Environment
	// Environment is the environment the root was loaded for: the one -t env= names, or
	// the default row. Empty when the specification declares no environments.
	Environment string
	// Tags are the tags the specification was evaluated with, as "name=value": the -t
	// values without the selector of the environment.
	Tags []string
	// Refresh is the default refresh age from $settings.refresh.
	Refresh string
	// Sandbox is $settings.sandbox: "on", "learn" or "off". Empty when unset.
	Sandbox string
	// Moves are the $from declarations: the record at From now belongs to
	// the resource declared at To.
	Moves []Move
	// Imports are the $import declarations by resource address.
	Imports   map[string]*Import
	Resources []*Resource
	// Discoveries are the discoveries in the specification, in the order they were
	// found.
	Discoveries []*Discovery
	// ProviderKeys lists every provider instance key in use, sorted.
	ProviderKeys []string
	// ProviderDecls are the provider structs found in the specification,
	// without the ones that only pass another provider on.
	ProviderDecls []*ProviderDecl
	decls         []*ProviderDecl
	pending       []pendingResource
	moves         []pendingMove
	Outputs       []*Output
	Policies      []*Policy

	// byAddr finds a resource by address; it is built on first use and again when
	// the number of resources changes.
	byAddrMu sync.Mutex
	byAddr   map[string]*Resource
	byAddrN  int
}

// Move is one $from declaration.
type Move struct {
	From string
	// Also lists the other addresses the record may have, after From: the first address
	// (From, then these) that exists in the state is the one that moves.
	Also []string
	To   string
	// Prefix means From and To are paths with resources below them rather
	// than the address of one resource.
	Prefix bool
}

// Import is the $import of a resource: the object that the first plan reads and
// adopts. It names the object by an id, the string that the provider documents for
// importing, or by an identity, the attributes of the identity schema of the
// resource type, which a list of the type gives. It has one of them.
type Import struct {
	Addr     string
	ID       string
	Identity map[string]any
}

// Label writes what the import names on one line: the id, or the identity as
// name=value pairs.
func (i *Import) Label() string {
	if i.Identity == nil {
		return i.ID
	}
	names := make([]string, 0, len(i.Identity))
	for n := range i.Identity {
		names = append(names, n)
	}
	sort.Strings(names)
	parts := make([]string, len(names))
	for k, n := range names {
		if s, ok := i.Identity[n].(string); ok {
			parts[k] = n + "=" + s
		} else {
			b, _ := json.Marshal(i.Identity[n])
			parts[k] = n + "=" + string(b)
		}
	}
	return strings.Join(parts, ",")
}

// StateConfig is the parsed $settings.state block.
type StateConfig struct {
	// Backend is "local" (the default), "s3" or "http".
	Backend   string
	Bucket    string
	Prefix    string
	Region    string
	Endpoint  string
	PathStyle bool
	// NoSnapshot is set by snapshot: false, which keeps the state from being read through a snapshot.
	NoSnapshot bool
	Profile    string
	// RoleARN is the IAM role the bucket is opened as; ExternalID and
	// SessionName qualify the assumption.
	RoleARN     string
	ExternalID  string
	SessionName string
	// Account is the 12-digit AWS account the credentials must belong to.
	Account   string
	AccessKey string
	SecretKey string
	// URL, Token, Username and Password belong to the http backend.
	URL      string
	Token    string
	Username string
	Password string
	// TokenEnv names the environment variable that holds the token of the http
	// backend. Empty means PRAVO_STATE_TOKEN.
	TokenEnv string
}

// Remote reports whether the state is on a server and not in a directory.
func (s StateConfig) Remote() bool { return s.Backend == "s3" || s.Backend == "http" }

// LoadOptions control CUE loading.
type LoadOptions struct {
	Tags    []string
	SysTags bool
	// Context is the trace the stages of loading are spans of; nil means none.
	Context context.Context
	// Env is the environment the specification is read in: the variables its
	// pravo.#Env nodes in $settings name, PRAVO_NO_PRUNE, and what the CUE module
	// loader reads (CUE_REGISTRY, CUE_CACHE_DIR, HOME). It is empty unless set;
	// the environment of the process is never consulted.
	Env env.Env
	// Extra holds files that are laid over the package for this load only, by name
	// relative to the package directory. Nothing is written. The viewer uses it to
	// load the specification as it would be with a snippet pasted in.
	Extra map[string]string

	// Mode is what the run does with the providers: ModeRead for a run that must not change
	// anything through them (a plan, a drift check), ModeWrite for one that may (an apply). A
	// specification reads it as $mode. The zero value is ModeWrite.
	Mode Mode

	// environment is the environment that Load picked, for the settings that are read
	// again while the package loads: Tags no longer holds the selector then.
	environment string
	// declaredOnly reads $environments without selecting one of them, for a command that
	// looks at them all.
	declaredOnly bool

	// LazyState keeps an error in $settings.state in Root.StateErr instead of failing the
	// load, for a command that never opens the state: init, gen and the providers
	// commands need no state location, so a bucket that comes from a tag need not be given.
	// A caller that opens the state checks StateErr first (Root.RequireState).
	LazyState bool
}

// stage starts the span of a stage of loading.
func (o LoadOptions) stage(name string) func(error) {
	ctx := o.Context
	if ctx == nil {
		ctx = context.Background()
	}
	_, end := telemetry.Span(ctx, "config "+name)
	return end
}

// Load evaluates the package in dir.
func Load(dir string, opts LoadOptions) (*Root, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	files, err := checkPackageClauses(abs)
	if err != nil {
		return nil, err
	}
	// A specification that declares environments is loaded for one of them: the
	// selector comes off the tags, and $environment is filled in by a file laid over the
	// package.
	var envs []Environment
	env := ""
	if mayDeclareEnvironments(abs, files) {
		src, err := readSettingsSource(abs, opts)
		if err != nil {
			return nil, err
		}
		if src.envs != nil {
			envs, env = src.envs, src.env
			extra := map[string]string{}
			for k, v := range opts.Extra {
				extra[k] = v
			}
			extra[envOverlayName] = environmentFile(src.pkg, env)
			opts.Tags, opts.Extra, opts.environment = src.tags, extra, env
		}
	}
	opts.Env = RegistryEnv(opts.Env, abs)
	modeUsed := false
	if pkg, ok := usesMode(abs, files); ok {
		modeUsed = true
		extra := map[string]string{}
		for k, v := range opts.Extra {
			extra[k] = v
		}
		extra[modeOverlayName] = modeFile(pkg, opts.Mode)
		opts.Extra = extra
	}
	r, err := func() (*Root, error) {
		if overlay := pruneOverlay(abs, opts.Env); len(overlay) > 0 {
			if r, err := loadPackage(abs, files, opts, extraOverlay(abs, overlay, opts.Extra)); err == nil {
				r.Pruned = true
				return r, nil
			}
			// Whatever failed is loaded again with the packages whole, which is how a
			// type that the scan missed is found, and how the message names a position
			// in the file on disk.
		}
		return loadPackage(abs, files, opts, extraOverlay(abs, nil, opts.Extra))
	}()
	if err != nil {
		if env != "" {
			err = fmt.Errorf("%w\n(evaluated for the environment %s)", err, env)
		}
		return nil, err
	}
	r.Tags = opts.Tags
	r.Mode, r.UsesMode = opts.Mode.orWrite(), modeUsed
	r.Sources = slices.DeleteFunc(r.Sources, func(f string) bool { return f == filepath.Join(abs, modeOverlayName) })
	if envs != nil {
		r.Environments, r.Environment = envs, env
		r.Sources = slices.DeleteFunc(r.Sources, func(f string) bool { return f == filepath.Join(abs, envOverlayName) })
		if err := r.checkEnvironments(opts); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// extraOverlay adds the files of LoadOptions.Extra to an overlay.
func extraOverlay(abs string, overlay map[string]load.Source, extra map[string]string) map[string]load.Source {
	if len(extra) == 0 {
		return overlay
	}
	out := make(map[string]load.Source, len(overlay)+len(extra))
	for k, v := range overlay {
		out[k] = v
	}
	for name, text := range extra {
		out[filepath.Join(abs, name)] = load.FromString(text)
	}
	return out
}

// pruneOverlay is the overlay of the generated provider packages without the
// types that the specification does not use; see prune.go.
func pruneOverlay(abs string, e env.Env) map[string]load.Source {
	modRoot := FindModuleRoot(abs)
	if modRoot == "" {
		return nil
	}
	return prunedOverlay(modRoot, scanTypeUse(modRoot), e.Get("PRAVO_NO_PRUNE") != "")
}

// loadPackage loads the package in abs, with overlay replacing the files that
// it names.
func loadPackage(abs string, files []string, opts LoadOptions, overlay map[string]load.Source) (*Root, error) {
	cfg := &load.Config{Dir: abs, Tags: opts.Tags, Overlay: overlay, Env: loaderEnv(opts.Env)}
	if opts.SysTags {
		cfg.TagVars = load.DefaultTagVars()
	}
	end := opts.stage("load package")
	insts := load.Instances([]string{"."}, cfg)
	end(nil)
	if len(insts) == 0 {
		return nil, noSpecification(files, fmt.Errorf("no CUE package found in %s", abs))
	}
	inst := insts[0]
	if inst.Err != nil {
		return nil, noSpecification(files, ModuleNotFoundHint(fmt.Errorf("loading %s:\n%s", abs, cueerrors.Details(inst.Err, nil))))
	}
	ctx := cuecontext.New()
	end = opts.stage("evaluate")
	v := ctx.BuildInstance(inst)
	if err := v.Err(); err != nil {
		end(err)
		return nil, ModuleNotFoundHint(fmt.Errorf("evaluating %s:\n%s", abs, DetailsWithHints(v, err)))
	}
	end(nil)
	end = opts.stage("validate")
	if err := v.Validate(); err != nil {
		end(err)
		return nil, fmt.Errorf("invalid configuration:\n%s", DetailsWithHints(v, err))
	}
	end(nil)
	r := &Root{Dir: abs, PkgName: inst.PkgName, Ctx: ctx, Value: v, Providers: map[string]*ProviderReq{}, StatePath: DefaultStatePath}
	end = opts.stage("extract resources")
	r.collectTree(inst)
	err := r.extract(opts)
	end(err)
	if err != nil {
		return nil, err
	}
	return r, nil
}

func (r *Root) extract(opts LoadOptions) error {
	v := r.Value
	settings := v.LookupPath(cue.MakePath(cue.Str("$settings")))
	if settings.Exists() {
		if err := r.extractSettings(settings, opts.LazyState); err != nil {
			if err = r.settingsWithEnv(err, opts); err != nil {
				return err
			}
		}
	}
	if err := r.discover(); err != nil {
		return err
	}
	return nil
}

// RemoteState says where another root keeps its state.
type RemoteState struct {
	State StateConfig
	// Dir is the state directory of a local backend, absolute.
	Dir string
}

// Output is a value the root publishes: any struct built from pravo.#Output.
// Its name is its address, the path it sits at.
type Output struct {
	Name string
	Path cue.Path
	// Sensitive hides the value where outputs are listed.
	Sensitive bool
}

// Policy is a rule every plan is judged by: any struct built from
// pravo.#Policy. Its name is its address, the path it sits at.
type Policy struct {
	Name string
	Path cue.Path
	// Description is what the policy says it is for; empty when it says nothing.
	Description string
	// Why, Fix and Docs are what the policy says about why it exists, what to do to meet it and where it is explained; each is empty when it says nothing.
	Why, Fix, Docs string
	// Rule is the source of the rule struct, formatted, so that the same rule has one text and one digest. It is standalone CUE, unified with the judged plan document.
	Rule string
	// File is the file where the rule is written, and Fields the line of each of its
	// fields in that file, so that an error in the stored text can name the place the
	// author edits. Both are empty when the positions are not known.
	File   string
	Fields map[string]int
}

// ValuePath is where the published value sits.
func (o *Output) ValuePath() cue.Path {
	return cue.MakePath(append(o.Path.Selectors(), cue.Str("value"))...)
}

// hasResourcesUnder reports whether some declared resource sits below the
// path addr.
// CountMode is the number of declared nodes of a mode: managed, data, ephemeral or call.
func (r *Root) CountMode(mode string) int {
	n := 0
	for _, res := range r.Resources {
		if res.Mode == mode {
			n++
		}
	}
	return n
}

func (r *Root) hasResourcesUnder(addr string) bool {
	p := cue.ParsePath(addr)
	if p.Err() != nil {
		return false
	}
	want := p.Selectors()
	for _, res := range r.Resources {
		have := res.Path.Selectors()
		if len(have) <= len(want) {
			continue
		}
		match := true
		for i := range want {
			if have[i].String() != want[i].String() {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func validateProtocol(local string, pr *ProviderReq) error {
	switch pr.Protocol {
	case ProtocolTfplugin:
		if pr.Address != "" {
			return fmt.Errorf("provider %s: address applies to protocol %q, not %q", local, ProtocolReattach, ProtocolTfplugin)
		}
	case ProtocolReattach:
		if pr.Path != "" {
			return fmt.Errorf("provider %s: path starts a provider; protocol %q connects to one that is already running", local, ProtocolReattach)
		}
		if pr.Version != "" {
			return fmt.Errorf("provider %s: version does not apply to protocol %q: pravo does not install or select what it connects to", local, ProtocolReattach)
		}
	default:
		return fmt.Errorf("provider %s: unknown protocol %q (supported: %s)", local, pr.Protocol, strings.Join(Protocols, ", "))
	}
	return nil
}

func (r *Root) extractSettings(v cue.Value, lazyState bool) error {
	if fs, err := v.Fields(); err == nil {
		for fs.Next() {
			switch name := fs.Selector().Unquoted(); name {
			case "state", "refresh", "access", "sandbox":
			default:
				return fmt.Errorf("$settings.%s is not a setting (the block takes state, access, refresh and sandbox)", name)
			}
		}
	}
	if sb := v.LookupPath(cue.ParsePath("state")); sb.Exists() {
		st, path, err := parseState(sb, "$settings.state")
		switch {
		case err != nil && lazyState:
			r.StateErr = err
		case err != nil:
			return err
		default:
			r.State = st
			if path != "" {
				r.StatePath = path
			}
		}
	}
	if ab := v.LookupPath(cue.ParsePath("access")); ab.Exists() {
		dir, err := parseAccess(ab)
		if err != nil {
			return err
		}
		r.AccessDir = dir
	}
	if rp := v.LookupPath(cue.ParsePath("refresh")); rp.Exists() {
		s, err := rp.String()
		if err != nil {
			return fmt.Errorf("$settings.refresh: %w", err)
		}
		if !refreshAge.MatchString(s) {
			return fmt.Errorf("$settings.refresh: %q is not a refresh age; want \"always\", \"never\" or a duration such as \"30m\", \"6h\" or \"7d\"", s)
		}
		r.Refresh = s
	}
	return r.extractSandbox(v)
}

// extractSandbox reads $settings.sandbox.
func (r *Root) extractSandbox(v cue.Value) error {
	sb := v.LookupPath(cue.ParsePath("sandbox"))
	if !sb.Exists() {
		return nil
	}
	s, err := sb.String()
	if err != nil {
		return fmt.Errorf("$settings.sandbox: %w", err)
	}
	switch s {
	case "on", "learn", "off":
		r.Sandbox = s
		return nil
	}
	return fmt.Errorf("$settings.sandbox: %q is not a mode; want \"on\", \"learn\" or \"off\"", s)
}

// LoadSettings evaluates only the top-level "$settings" field of the package in
// dir, ignoring imports and everything else. It lets "pravo init" discover
// provider requirements when the full configuration cannot be loaded yet
// (for example because it imports generated packages that do not exist).
func LoadSettings(dir string) (*Root, error) {
	return LoadSettingsWith(dir, LoadOptions{})
}

// LoadSettingsWith is LoadSettings with the tags that the specification is
// loaded with, so that a block which depends on a tagged field is read with
// the value the tag is given.
func LoadSettingsWith(dir string, opts LoadOptions) (*Root, error) {
	r, notes, err := loadSettings(dir, opts, true)
	return r, notes.after(err)
}

// loadSettings is LoadSettingsWith that also returns the environment variables
// that the block reads through a pravo.#Env and that have no value.
func loadSettings(dir string, opts LoadOptions, scan bool) (root *Root, notes envNotes, err error) {
	src, err := readSettingsSource(dir, opts)
	if err != nil {
		return nil, notes, err
	}
	ctx := src.ctx
	otherDecls, notes := readableDecls(ctx, src.others, opts.Env)
	build := func(decls []ast.Decl) (cue.Value, error) { return compileDecls(ctx, decls) }
	v, err := build(append(append([]ast.Decl{}, otherDecls...), src.pravoDecls...))
	if err != nil {
		// Something the block does not need could not be evaluated; read the
		// block on its own.
		if v, err = build(src.pravoDecls); err != nil {
			return nil, notes, fmt.Errorf("evaluating pravo settings:\n%s", DetailsWithHints(v, err))
		}
	}
	r := &Root{Dir: src.abs, PkgName: src.pkg, Ctx: ctx, Value: v, Providers: map[string]*ProviderReq{}, StatePath: DefaultStatePath, ModRoot: FindModuleRoot(src.abs),
		Environments: src.envs, Environment: src.env}
	if settings := v.LookupPath(cue.MakePath(cue.Str("$settings"))); settings.Exists() {
		if err := r.extractSettings(settings, opts.LazyState); err != nil {
			if src.env != "" {
				err = fmt.Errorf("%w\n(in the settings of the environment %s)", err, src.env)
			}
			return nil, notes, err
		}
	}
	if !scan {
		return r, notes, nil
	}
	// The providers the code needs are the ones whose definitions it imports;
	// the module, not just this root, may import them.
	scanDir := src.abs
	if r.ModRoot != "" {
		scanDir = r.ModRoot
	}
	reqs, err := ScanProviders(scanDir)
	if err != nil {
		return nil, notes, err
	}
	r.Providers = reqs
	return r, notes, nil
}

// settingsSource is what the settings of a root are read from without the imports:
// the declarations of the block, and the other top-level declarations it may refer to.
type settingsSource struct {
	abs, pkg string
	ctx      *cue.Context
	// pravoDecls are $settings, $environments and the $environment that pravo fills,
	// each with the references into imported packages taken out.
	pravoDecls []ast.Decl
	others     candidates
	// envs and env are the environments that $environments declares and the one this
	// read is for; nil and "" without $environments.
	envs []Environment
	env  string
	// files are the files of the package, as the loader parsed them.
	files []*ast.File
	// tags are the tags that the CUE loader was given: the selector -t env= is not one
	// of them when the specification declares environments.
	tags []string
}

// readSettingsSource parses the files of the package in dir, with the tags injected and the
// imports unresolved, and gathers what $settings may refer to. When the files declare
// $environments, it reads them, picks the environment of the run, and adds the
// declaration of $environment.
func readSettingsSource(dir string, opts LoadOptions) (*settingsSource, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	names, err := checkPackageClauses(abs)
	if err != nil {
		return nil, err
	}
	src := &settingsSource{abs: abs, ctx: cuecontext.New(), tags: opts.Tags}
	parse := func(tags []string) error {
		src.files, src.pkg = nil, ""
		if len(names) == 0 {
			return nil
		}
		// The loader reads the files and injects the tags; the imports stay
		// unresolved.
		cfg := &load.Config{Dir: abs, Tags: tags, SkipImports: true, Env: loaderEnv(opts.Env)}
		if opts.SysTags {
			cfg.TagVars = load.DefaultTagVars()
		}
		insts := load.Instances([]string{"."}, cfg)
		if len(insts) == 0 {
			return fmt.Errorf("no CUE package found in %s", abs)
		}
		if insts[0].Err != nil {
			return fmt.Errorf("loading %s:\n%s", abs, cueerrors.Details(insts[0].Err, nil))
		}
		src.files, src.pkg = insts[0].Files, insts[0].PkgName
		return nil
	}
	envName, envGiven := "", false
	withEnvs := mayDeclareEnvironments(abs, names)
	if withEnvs {
		src.tags, envName, envGiven = splitEnvTag(opts.Tags)
		if opts.environment != "" {
			envName, envGiven = opts.environment, true
		}
	}
	if err := parse(src.tags); err != nil {
		return nil, err
	}
	if withEnvs && !topEnvironments(src.files) {
		// The text looked like a declaration and is not one at the top level: the tags are
		// the specification's own.
		withEnvs, src.tags = false, opts.Tags
		if envGiven {
			if err := parse(src.tags); err != nil {
				return nil, err
			}
		}
	}
	if withEnvs {
		if where := envTagField(abs, src.files); where != "" {
			return nil, fmt.Errorf("%s: a field carries @tag(%s), and $environments selects the environment with --env NAME: remove the tag, and read the name as $environment.$name", where, EnvTag)
		}
	}
	// The pravo block is read before the imports can resolve. It may refer to
	// other top-level fields (a tagged env, say), so those that do not
	// themselves depend on an import are included.
	var envDecls []ast.Decl
	for _, f := range src.files {
		if strings.HasSuffix(f.Filename, "_gen.cue") {
			continue
		}
		aliases := map[string]bool{}
		pravoAlias := "" // what the file calls pravo.dev/pravo
		for imp := range f.ImportSpecs() {
			if imp.Name != nil {
				aliases[imp.Name.Name] = true
			} else if ip, err := strconv.Unquote(imp.Path.Value); err == nil {
				aliases[path.Base(ip)] = true
			}
			if ip, err := strconv.Unquote(imp.Path.Value); err == nil && ip == "pravo.dev/pravo" {
				pravoAlias = path.Base(ip)
				if imp.Name != nil {
					pravoAlias = imp.Name.Name
				}
			}
		}
		for _, d := range f.Decls {
			if let, ok := d.(*ast.LetClause); ok {
				src.others = append(src.others, candidate{decl: let, val: let.Expr, label: let.Ident.Name, imports: mentionsAny(let.Expr, aliases)})
				continue
			}
			fld, ok := d.(*ast.Field)
			if !ok {
				continue
			}
			switch name, _, _ := ast.LabelName(fld.Label); {
			case name == "$settings" || (withEnvs && name == "$environments"):
				// $settings: pravo.#Settings & {...} is read as $settings: {...}.
				cp := *fld
				if v := dropImportRefs(fld.Value, aliases); v != nil {
					cp.Value = v
				} else {
					cp.Value = &ast.StructLit{}
				}
				src.pravoDecls = append(src.pravoDecls, &cp)
				if name == "$environments" {
					envDecls = append(envDecls, &cp)
				}
			default:
				c := candidate{decl: fld, val: fld.Value, label: name}
				// A pravo.#Env is read from its variable, as the run does, so
				// that a setting can name a bucket by one.
				if plain, ok := envOperand(fld, pravoAlias); ok {
					c.val, c.env = plain, true
				}
				c.imports = mentionsAny(c.val, aliases)
				// A definition of your own, such as #Row: pravo.#Environment & {...}, and a
				// typed $environment: #Row are read without the schema, as $settings is, so
				// that the rows can be typed by it.
				if c.imports && (strings.HasPrefix(name, "#") || name == "$environment") {
					if v := dropImportRefs(c.val, aliases); v != nil && !mentionsAny(v, aliases) {
						// What the schema allowed, such as $after, stays allowed.
						v = &ast.StructLit{Elts: []ast.Decl{&ast.EmbedDecl{Expr: v}, &ast.Ellipsis{}}}
						cp := *fld
						cp.Value = v
						c.decl, c.val, c.imports = &cp, v, false
					}
				}
				src.others = append(src.others, c)
			}
		}
	}
	if !withEnvs {
		return src, nil
	}
	// The rows may refer to other top-level fields, as the settings may.
	otherDecls, _ := readableDecls(src.ctx, src.others, opts.Env)
	ev, err := compileDecls(src.ctx, append(append([]ast.Decl{}, otherDecls...), envDecls...))
	if err != nil {
		first := err
		if ev, err = compileDecls(src.ctx, envDecls); err != nil {
			// The rows need the fields beside them, such as a #Row that types them: the first
			// error says what is wrong with the rows.
			return nil, fmt.Errorf("evaluating $environments:\n%s", cueerrors.Details(first, nil))
		}
	}
	if src.envs, err = parseEnvironments(ev.LookupPath(cue.MakePath(cue.Str("$environments")))); err != nil {
		return nil, err
	}
	if opts.declaredOnly {
		return src, nil
	}
	if src.env, err = selectEnvironment(src.envs, envName, envGiven); err != nil {
		return nil, err
	}
	decls, err := environmentDecls(src.env)
	if err != nil {
		return nil, err
	}
	src.pravoDecls = append(src.pravoDecls, decls...)
	return src, nil
}

// StateFile returns the absolute path of the state directory.
func (r *Root) StateFile() string {
	if filepath.IsAbs(r.StatePath) {
		return r.StatePath
	}
	return filepath.Join(r.Dir, r.StatePath)
}

// Resource looks up a declaration by address.
func (r *Root) Resource(addr string) *Resource {
	r.byAddrMu.Lock()
	defer r.byAddrMu.Unlock()
	if r.byAddr == nil || r.byAddrN != len(r.Resources) {
		r.byAddr, r.byAddrN = make(map[string]*Resource, len(r.Resources)), len(r.Resources)
		for _, res := range r.Resources {
			// The first of two resources with one address is the one found.
			if _, ok := r.byAddr[res.Address()]; !ok {
				r.byAddr[res.Address()] = res
			}
		}
	}
	return r.byAddr[addr]
}

// ModuleDir returns the cue.mod directory of the root's module: in the root
// itself or in an ancestor shared with other roots. When there is none it
// returns where one would be created (in the root) and false.
func (r *Root) ModuleDir() (string, bool) {
	if r.ModRoot != "" {
		return filepath.Join(r.ModRoot, "cue.mod"), true
	}
	return filepath.Join(r.Dir, "cue.mod"), false
}

// SharedModule reports whether the root lives below its module root, so
// that other roots may share the module's generated provider packages.
func (r *Root) SharedModule() bool {
	return r.ModRoot != "" && r.ModRoot != r.Dir
}

// cueFilesOf lists the CUE files that a root digests: those of its package directory and of
// cue.mod, in sorted order.
func cueFilesOf(dir string) ([]string, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.cue"))
	if err != nil {
		return nil, err
	}
	_ = filepath.WalkDir(filepath.Join(dir, "cue.mod"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".cue") {
			files = append(files, p)
		}
		return nil
	})
	sort.Strings(files)
	return files, nil
}

// digestFrame writes one file into a digest: its name, its length and its bytes. A digest of
// files is made only with it, so that the fingerprint of a root, the hash of a module and a saved
// plan that compares them frame a file the same way.
func digestFrame(h hash.Hash, name string, data []byte) {
	fmt.Fprintf(h, "%s\x00%d\x00", name, len(data))
	h.Write(data)
}

// Fingerprint digests every CUE file of the root (the package directory and
// cue.mod), so that a saved plan can detect configuration changes.
func Fingerprint(dir string) (string, error) {
	h := sha256.New()
	files, err := cueFilesOf(dir)
	if err != nil {
		return "", err
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return "", err
		}
		rel, _ := filepath.Rel(dir, f)
		digestFrame(h, filepath.ToSlash(rel), data)
	}
	return hex.EncodeToString(h.Sum(nil))[:32], nil
}

// FileHashes lists the files that Fingerprint(dir) digests, each by its path
// below dir and a short digest of its contents.
func FileHashes(dir string) (map[string]string, error) {
	files, err := cueFilesOf(dir)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		rel, _ := filepath.Rel(dir, f)
		out[filepath.ToSlash(rel)] = shortDigest(data)
	}
	return out, nil
}

// dropImportRefs removes operands of a unification that are references into
// an imported package, which cannot be resolved while only the pravo block
// is being read.
func dropImportRefs(e ast.Expr, aliases map[string]bool) ast.Expr {
	switch x := e.(type) {
	case *ast.BinaryExpr:
		if x.Op.String() != "&" {
			return e
		}
		l, r := dropImportRefs(x.X, aliases), dropImportRefs(x.Y, aliases)
		switch {
		case l == nil && r == nil:
			return nil
		case l == nil:
			return r
		case r == nil:
			return l
		}
		cp := *x
		cp.X, cp.Y = l, r
		return &cp
	case *ast.SelectorExpr:
		if id, ok := x.X.(*ast.Ident); ok && aliases[id.Name] {
			return nil
		}
	case *ast.StructLit:
		// The same applies to fields inside the struct: state: p.#S3State &
		// {...} is read as state: {...}.
		cp := *x
		cp.Elts = nil
		for _, el := range x.Elts {
			fld, ok := el.(*ast.Field)
			if !ok {
				cp.Elts = append(cp.Elts, el)
				continue
			}
			v := dropImportRefs(fld.Value, aliases)
			if v == nil {
				continue
			}
			f := *fld
			f.Value = v
			cp.Elts = append(cp.Elts, &f)
		}
		return &cp
	}
	return e
}

// mentionsAny reports whether the expression refers to any of the names.
func mentionsAny(e ast.Expr, names map[string]bool) bool {
	found := false
	var visit func(n ast.Node) bool
	visit = func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.Ident:
			if names[x.Name] {
				found = true
			}
		case *ast.Field:
			// A label names what the field declares, not what it refers to:
			// {data: 1} does not mention a field called data.
			if _, ok := x.Label.(*ast.Ident); ok {
				ast.Walk(x.Value, visit, nil)
				return false
			}
		case *ast.SelectorExpr:
			ast.Walk(x.X, visit, nil)
			return false
		case *ast.LetClause:
			ast.Walk(x.Expr, visit, nil)
			return false
		}
		return !found
	}
	ast.Walk(e, visit, nil)
	return found
}

// envVarRe is what the name of an environment variable may be.
var envVarRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// parseAccess reads $settings.access: the directory of the readers file.
func parseAccess(ab cue.Value) (string, error) {
	if fs, err := ab.Fields(); err == nil {
		for fs.Next() {
			if name := fs.Selector().Unquoted(); name != "dir" {
				return "", fmt.Errorf("$settings.access.%s is not a setting (the block takes dir)", name)
			}
		}
	}
	d := ab.LookupPath(cue.ParsePath("dir"))
	if !d.Exists() {
		return "", nil
	}
	s, err := d.String()
	if err != nil {
		if !d.IsConcrete() {
			return "", fmt.Errorf("$settings.access.dir is not concrete: %w\n(if it depends on the environment, write it with $environment.$name)", err)
		}
		return "", fmt.Errorf("$settings.access.dir: %w", err)
	}
	if strings.TrimSpace(s) == "" {
		return "", errors.New("$settings.access.dir is empty: leave it out to use .pravo/access")
	}
	return s, nil
}

// RequireState is the error to return before the state of the root is opened: why the
// state settings could not be read, when the root was loaded with LazyState.
func (r *Root) RequireState() error { return r.StateErr }

// notSetError is the error for a setting that has no value. err is what reading it gave
// and is never nil here. When the value comes from an @tag, the message names the tag and
// how to pass it.
func notSetError(label, name string, f cue.Value, err error) error {
	if tag := tagOf(f); tag != "" {
		return fmt.Errorf("%s.%s is not set: it comes from @tag(%s); pass -t %s=...", label, name, tag, tag)
	}
	if err == nil {
		err = errors.New("no value")
	}
	return fmt.Errorf("%s.%s is not concrete: %w\n(if it depends on a tagged field such as env, pass -t env=...; if its value is a field of the same name, as in %s: %s, the name refers to the field itself; give the other field a different name)", label, name, err, name, name)
}

// tagOf is the name that the @tag attribute on a field, or on a field it refers to, gives, or "".
func tagOf(v cue.Value) string {
	return tagWithin(v, 8)
}

func tagWithin(v cue.Value, depth int) string {
	if depth == 0 {
		return ""
	}
	if a := v.Attribute("tag"); a.Err() == nil {
		if s, err := a.String(0); err == nil {
			if n, _, _ := strings.Cut(s, ","); n != "" {
				return n
			}
		}
	}
	if root, path := v.ReferencePath(); len(path.Selectors()) > 0 {
		return tagWithin(root.LookupPath(path), depth-1)
	}
	if op, args := v.Expr(); op == cue.AndOp {
		for _, a := range args {
			if n := tagWithin(a, depth-1); n != "" {
				return n
			}
		}
	}
	return ""
}

// parseState reads a state location, as it appears in $settings.state and in
// a pravo.#RemoteOutputs: the s3 settings, or a local directory path. label
// names it in errors.
// checkS3Fields refuses the settings of the s3 backend with another backend.
func checkS3Fields(sb cue.Value, st StateConfig, label string) error {
	if st.Backend != "s3" {
		for _, f := range []string{"bucket", "prefix", "region", "endpoint", "profile", "role_arn", "external_id", "session_name", "account", "access_key", "secret_key", "path_style", "snapshot"} {
			if sb.LookupPath(cue.ParsePath(f)).Exists() {
				return fmt.Errorf("%s.%s belongs to the s3 backend: set backend: \"s3\", or remove it", label, f)
			}
		}
	}
	return nil
}

// checkRole refuses an external ID or a session name with no role to qualify, and an account that is not 12 digits.
func checkRole(st StateConfig, label string) error {
	if st.Backend == "s3" && st.RoleARN == "" && (st.ExternalID != "" || st.SessionName != "") {
		return fmt.Errorf("%s.external_id and %s.session_name qualify role_arn: set role_arn, or remove them", label, label)
	}
	if st.Backend == "s3" && st.Account != "" && !ValidAccount(st.Account) {
		return fmt.Errorf("%s.account %q is not a 12-digit AWS account ID", label, st.Account)
	}
	return nil
}

func parseState(sb cue.Value, label string) (StateConfig, string, error) {
	var st StateConfig
	var path string
	if sp := sb.LookupPath(cue.ParsePath("path")); sp.Exists() {
		s, err := sp.String()
		if err != nil {
			if sp.Err() != nil || sp.Validate(cue.Concrete(true)) != nil {
				return st, "", fmt.Errorf("%s.path is not concrete: %w\n(if it depends on a tagged field such as env, pass -t env=...)", label, err)
			}
			return st, "", fmt.Errorf("%s.path: %w", label, err)
		}
		path = s
	}
	str := func(name string) (string, error) {
		f := sb.LookupPath(cue.ParsePath(name))
		if !f.Exists() {
			return "", nil
		}
		// A field that has a default (string | *"x") is not concrete, but it has a value:
		// String reads the default, and fails only when there is none.
		s, err := f.String()
		if err != nil {
			if !f.IsConcrete() {
				return "", notSetError(label, name, f, err)
			}
			return "", fmt.Errorf("%s.%s: %w", label, name, err)
		}
		return s, nil
	}
	var err error
	fields := map[string]*string{
		"backend": &st.Backend, "bucket": &st.Bucket, "prefix": &st.Prefix, "region": &st.Region,
		"endpoint": &st.Endpoint, "profile": &st.Profile, "role_arn": &st.RoleARN, "external_id": &st.ExternalID, "session_name": &st.SessionName, "account": &st.Account, "access_key": &st.AccessKey, "secret_key": &st.SecretKey,
		"url": &st.URL, "token": &st.Token, "username": &st.Username, "password": &st.Password, "token_env": &st.TokenEnv,
	}
	for name, dst := range fields {
		if *dst, err = str(name); err != nil {
			return st, "", err
		}
	}
	if ps := sb.LookupPath(cue.ParsePath("path_style")); ps.Exists() {
		b, err := ps.Bool()
		if err != nil {
			return st, "", fmt.Errorf("%s.path_style: %w", label, err)
		}
		st.PathStyle = b
	}
	if sn := sb.LookupPath(cue.ParsePath("snapshot")); sn.Exists() {
		b, err := sn.Bool()
		if err != nil {
			return st, "", fmt.Errorf("%s.snapshot: %w", label, err)
		}
		st.NoSnapshot = !b
	}
	switch st.Backend {
	case "", "local", "s3", "http":
	default:
		return st, "", fmt.Errorf("%s.backend: unknown backend %q (want local, s3 or http)", label, st.Backend)
	}
	if st.Backend == "" && st.Bucket != "" {
		// A bucket can only mean the s3 backend.
		st.Backend = "s3"
	}
	if err := checkS3Fields(sb, st, label); err != nil {
		return st, "", err
	}
	if st.Backend != "http" {
		for _, f := range []string{"url", "token", "username", "password", "token_env"} {
			if sb.LookupPath(cue.ParsePath(f)).Exists() {
				return st, "", fmt.Errorf("%s.%s belongs to the http backend: set backend: \"http\", or remove it", label, f)
			}
		}
	}
	if st.Remote() && sb.LookupPath(cue.ParsePath("path")).Exists() {
		return st, "", fmt.Errorf("%s.path belongs to the local backend: remove it, or remove backend: %q", label, st.Backend)
	}
	if err := checkRole(st, label); err != nil {
		return st, "", err
	}
	if st.Backend == "s3" && st.Bucket == "" {
		return st, "", fmt.Errorf("%s.bucket is required when backend is s3", label)
	}
	if st.Backend == "http" {
		if st.URL == "" {
			return st, "", fmt.Errorf("%s.url is required when backend is http", label)
		}
		if st.Token != "" && (st.Username != "" || st.Password != "") {
			return st, "", fmt.Errorf("%s: set token, or username and password, not both", label)
		}
		if st.TokenEnv != "" && st.Token != "" {
			return st, "", fmt.Errorf("%s: set token, or token_env, not both: token_env names the variable that holds the token", label)
		}
		if st.TokenEnv != "" && !envVarRe.MatchString(st.TokenEnv) {
			return st, "", fmt.Errorf("%s.token_env: %q is not the name of an environment variable; it names the variable that holds the token, never the token", label, st.TokenEnv)
		}
	}
	return st, path, nil
}

// ValidAccount reports whether s is 12 digits, as an AWS account ID is.
func ValidAccount(s string) bool {
	if len(s) != 12 {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}
