package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"cuelang.org/go/cue"
	"github.com/hashicorp/go-version"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"go.opentelemetry.io/otel/attribute"

	"github.com/pravo-systems/pravo/internal/config"
	"github.com/pravo-systems/pravo/internal/convert"
	"github.com/pravo-systems/pravo/internal/env"
	"github.com/pravo-systems/pravo/internal/filelock"
	"github.com/pravo-systems/pravo/internal/plog"
	"github.com/pravo-systems/pravo/internal/plugin"
	"github.com/pravo-systems/pravo/internal/plugin/netcap"
	"github.com/pravo-systems/pravo/internal/registry"
	"github.com/pravo-systems/pravo/internal/schema"
	"github.com/pravo-systems/pravo/internal/state"
	"github.com/pravo-systems/pravo/internal/telemetry"
)

// ResolvedProvider is a provider requirement resolved to a binary on disk.
type ResolvedProvider struct {
	Req     *config.ProviderReq
	Version string
	Path    string
	Hash    string
	// BinaryHash is the "sha256:<hex>" of the provider executable on disk, and
	// recordBinary says that the lock file may take it when it holds none.
	BinaryHash   string
	recordBinary bool
	// pinnedBinary is the digest that the lock file holds for the executable, when
	// the executable is still to be compared with it: verifyBinary does, before the
	// provider is started.
	pinnedBinary string
	digest       func() (string, error)
	// Signer is the fingerprint of the key that signed the checksum list of the
	// archive that was downloaded, and recordSigner says that the lock file may take it.
	Signer       string
	recordSigner bool
	// Protocol is how pravo talks to the provider (config.ProtocolTfplugin
	// or config.ProtocolReattach); Reattach is set for the latter.
	Protocol string
	Reattach *plugin.Reattachment
}

// Reattached reports whether the provider is a process pravo did not start.
func (r *ResolvedProvider) Reattached() bool { return r.Protocol == config.ProtocolReattach }

// resolveReattach decides whether the provider is reached by reattaching:
// either its declaration says so, or TF_REATTACH_PROVIDERS names it (the
// way debuggers and provider test harnesses hand a running provider over).
func (m *Providers) resolveReattach(local string, req *config.ProviderReq) (*ResolvedProvider, error) {
	reattach, err := plugin.ReattachFromEnv(m.Env, req.Source.String(), req.Source.Namespace+"/"+req.Source.Type)
	if err != nil {
		return nil, fmt.Errorf("provider %s: %w", local, err)
	}
	var ra *plugin.Reattachment
	switch {
	case reattach != nil:
		ra = reattach
		m.Log(fmt.Sprintf("provider %s: reattaching to %s (TF_REATTACH_PROVIDERS)", local, ra))
	case req.Protocol == config.ProtocolReattach:
		if req.Address == "" {
			return nil, fmt.Errorf("provider %s: protocol %q needs an address (unix:///path/to/socket or tcp://127.0.0.1:port)", local, config.ProtocolReattach)
		}
		parsed, err := plugin.ParseAddress(req.Address)
		if err != nil {
			return nil, fmt.Errorf("provider %s: %w", local, err)
		}
		ra = &parsed
	default:
		return nil, nil
	}
	return &ResolvedProvider{Req: req, Version: "reattach", Protocol: config.ProtocolReattach, Reattach: ra}, nil
}

// instanceName is how the specification writes the provider instance key, such as "$aws", the path of its block. An implied
// provider has no block and keeps its key.
func (m *Providers) instanceName(key string) string {
	if m == nil || m.Root == nil {
		return key
	}
	if p, ok := m.Root.ProviderPath(key); ok {
		return p.String()
	}
	return key
}

// Providers manages provider processes for one run.
type Providers struct {
	Root     *config.Root
	Registry *registry.Client
	Resolved map[string]*ResolvedProvider // by local name
	Log      func(string)
	// Event, when set, receives the steps of readying each provider for a view of an init:
	// Kind "init", the local name in Addr.
	Event func(Event)
	// Env is the environment the providers run in and are looked for by:
	// TF_REATTACH_PROVIDERS, PRAVO_RECORD, PRAVO_REPLAY, PRAVO_LOG and the rest of
	// what a provider process is given. It is empty unless the caller sets it.
	Env env.Env

	mu         sync.Mutex
	schemas    map[string]*schema.ProviderSchema // by local name
	instances  map[string]*instance              // by provider key
	configured map[string]error
	// ConfigValue returns the configuration value used for provider blocks.
	ConfigValue cue.Value
	// ConfigConvert, when set, converts the current (filled) configuration
	// of provider.<key> against its block schema; the engine provides it so
	// that provider configuration can reference applied resources and
	// ephemeral values.
	ConfigConvert func(key string, blk *schema.Block) (tftypes.Value, error)

	// Init is set by the commands that ready the providers for the others (pravo
	// init). They compare each installed executable with the lock file at once, where
	// the others do when the provider starts, and complete the cached schemas.
	Init bool

	// digests holds the reads of the executables by path (digestOf).
	digests map[string]func() (string, error)

	// launch, when set, starts every provider in place of the binary on disk.
	launch func(local string, rp *ResolvedProvider) (plugin.Provider, error)
}

type instance struct {
	p          plugin.Provider
	reattached bool
	key        string
	mu         sync.Mutex
	cfg        bool
	// partial is set when the configuration had a value that was not known yet: one
	// that refers to a resource the plan has still to create.
	partial bool
}

// recording is how the providers are recorded or replayed, from the environment.
func (m *Providers) recording() plugin.Recording { return plugin.RecordingFrom(m.Env) }

// NewProviders creates an empty manager.
func NewProviders(root *config.Root, reg *registry.Client) *Providers {
	return &Providers{
		Root: root, Registry: reg, Resolved: map[string]*ResolvedProvider{},
		schemas: map[string]*schema.ProviderSchema{}, instances: map[string]*instance{},
		configured: map[string]error{}, digests: map[string]func() (string, error){}, Log: func(string) {},
	}
}

// EnsureRequirement adds an implied requirement for a provider local name
// (used for resources that exist only in state).
func (m *Providers) EnsureRequirement(local string) {
	if _, ok := m.Root.Providers[local]; !ok {
		m.Root.Providers[local] = &config.ProviderReq{
			LocalName: local, Implied: true, Protocol: config.ProtocolTfplugin,
			Source: registry.Source{Host: registry.DefaultHost, Namespace: "hashicorp", Type: local},
		}
	}
}

// Resolve selects versions and makes sure binaries are installed. With
// upgrade set, the lock file is ignored when choosing versions. install
// controls whether missing providers may be downloaded.
func (m *Providers) Resolve(ctx context.Context, lock *Lock, upgrade, install bool) error {
	locals := make([]string, 0, len(m.Root.Providers))
	for l := range m.Root.Providers {
		locals = append(locals, l)
	}
	sort.Strings(locals)
	for _, local := range locals {
		req := m.Root.Providers[local]
		if m.recording().Replaying() {
			ver := "replay"
			if e, ok := lock.Providers[req.Source.String()]; ok {
				ver = e.Version
			}
			m.Resolved[local] = &ResolvedProvider{Req: req, Version: ver, Path: "(replay)", Protocol: config.ProtocolTfplugin}
			continue
		}
		if req.Protocol == "" {
			req.Protocol = config.ProtocolTfplugin
		}
		rr, err := m.resolveReattach(local, req)
		if err != nil {
			return err
		}
		if rr != nil {
			m.Resolved[local] = rr
			continue
		}
		if req.Path != "" {
			plog.Debug(ctx, "provider from a path", "provider", local, "path", req.Path)
			p := req.Path
			if st, err := os.Stat(p); err == nil && st.IsDir() {
				bin, ok := registry.FindBinary(p, req.Source.Type)
				if !ok {
					return fmt.Errorf("provider %s: no terraform-provider-%s executable in %s", local, req.Source.Type, p)
				}
				p = bin
			} else if err != nil {
				return fmt.Errorf("provider %s: %w", local, err)
			}
			m.Resolved[local] = &ResolvedProvider{Req: req, Version: "dev", Path: p, Protocol: config.ProtocolTfplugin}
			continue
		}
		m.step(local, "start", "checking")
		ver := ""
		if e, ok := lock.Providers[req.Source.String()]; ok && !upgrade {
			if req.Version == "" || satisfies(e.Version, req.Version) {
				ver = e.Version
				plog.Debug(ctx, "provider version from the lock file", "provider", local, "version", ver, "constraint", req.Version)
			} else {
				plog.Debug(ctx, "locked version does not satisfy the constraint", "provider", local, "locked", e.Version, "constraint", req.Version)
			}
		}
		if ver == "" {
			if !install {
				return fmt.Errorf("provider %s (%s) is not locked; run \"pravo init\"", local, req.Source.Display())
			}
			m.step(local, "stage", "resolving")
			rctx, end := setup(ctx, "resolve provider "+local, attribute.String("pravo.provider.source", req.Source.Display()))
			v, err := m.Registry.Resolve(rctx, req.Source, req.Version)
			end(err)
			if err != nil {
				return err
			}
			ver = v
			plog.Debug(ctx, "provider version resolved", "provider", local, "source", req.Source.String(), "constraint", req.Version, "version", ver)
		}
		rp := &ResolvedProvider{Req: req, Version: ver, Protocol: config.ProtocolTfplugin}
		if p, ok := m.Registry.FindInstalled(req.Source, ver); ok {
			rp.Path = p
			plog.Debug(ctx, "provider found installed", "provider", local, "source", req.Source.String(), "version", ver, "path", p, "constraint", req.Version)
		} else {
			plog.Debug(ctx, "provider not installed", "provider", local, "source", req.Source.String(), "version", ver)
			if !install {
				return fmt.Errorf("provider %s v%s is not installed; run \"pravo init\"", req.Source.Display(), ver)
			}
			mirror, mirrored := m.Registry.MirrorOf(req.Source)
			if mirrored {
				if err := m.checkMirrorPin(lock, req.Source, mirror, ver); err != nil {
					return err
				}
			}
			ictx, end := setup(ctx, "install provider "+local, attribute.String("pravo.provider.source", req.Source.Display()), attribute.String("pravo.provider.version", ver))
			m.step(local, "stage", "fetching")
			ictx = m.downloadView(ictx, local)
			res, err := m.Registry.Install(ictx, req.Source, ver, m.Log)
			end(err)
			if err != nil {
				return err
			}
			rp.Path, rp.Hash = res.Path, res.Hash
			rp.Signer, rp.recordSigner = res.Signer, res.Signer != ""
			if err := checkInstalledArchive(lock, req.Source, ver, res, mirror, mirrored); err != nil {
				return err
			}
		}
		if rp.Hash == "" && install && !m.mirrored(req.Source) {
			if err := m.pinFound(ctx, lock, local, rp); err != nil {
				return err
			}
		}
		if err := m.checkBinary(lock, rp, install); err != nil {
			return err
		}
		m.Resolved[local] = rp
	}
	return nil
}

// checkInstalledArchive compares what an install gave with what the lock file pins for the
// version: the key that signed the checksum list, and the hash of the archive for this
// platform. What differs is removed and refused. mirrored is whether the archive came from the
// mirror repository, which has no signed checksum list.
func checkInstalledArchive(lock *Lock, src registry.Source, ver string, res *registry.InstallResult, mirror registry.Source, mirrored bool) error {
	e, ok := lock.Providers[src.String()]
	if !ok || e.Version != ver {
		return nil
	}
	plat := registry.CurrentPlatform().String()
	if want := e.Hashes[SignerKey]; want != "" && want != res.Signer && !mirrored {
		_ = os.RemoveAll(filepath.Dir(res.Path))
		got := res.Signer
		if got == "" {
			got = "no signature"
		}
		return fmt.Errorf("provider %s v%s: the checksum list was signed by %s, but %s pins the key %s. The registry changed its signing key or stopped signing. If that is expected, remove the %q line from the lock file and run \"pravo init\"", src.Display(), ver, got, LockFileName, want, SignerKey)
	}
	want, ok := e.Hashes[plat]
	if !ok || want == res.Hash {
		return nil
	}
	_ = os.RemoveAll(filepath.Dir(res.Path))
	if mirrored {
		return fmt.Errorf("provider %s v%s: the archive for %s in the mirror %s is %s, but %s pins %s. The mirror holds other bytes than the source gave. Nothing was installed and the public registry was not asked; publish the pinned archive to the mirror with \"pravo providers mirror\"", src.Display(), ver, plat, mirror.Display(), res.Hash, LockFileName, want)
	}
	return fmt.Errorf("provider %s v%s: the downloaded archive for %s is %s, but %s pins %s; a published version must not change. If this is expected, remove the hash from the lock file and run \"pravo init\"", src.Display(), ver, plat, res.Hash, LockFileName, want)
}

// mirrored reports whether the archives of src are downloaded from a mirror.
func (m *Providers) mirrored(src registry.Source) bool {
	_, ok := m.Registry.MirrorOf(src)
	return ok
}

// checkMirrorPin refuses to download from a mirror what the lock file does not pin. The mirror
// holds copies, and the lock file is what says which bytes the provider is: an archive is
// installed only when the lock file pins its hash for this platform, and the install is
// refused when the hash differs.
func (m *Providers) checkMirrorPin(lock *Lock, src, mirror registry.Source, ver string) error {
	plat := registry.CurrentPlatform().String()
	e, ok := lock.Providers[src.String()]
	if !ok || e.Version != ver || e.Hashes[plat] == "" {
		return fmt.Errorf("provider %s v%s is read from the mirror %s, and %s pins no hash for %s. A mirror is not trusted to say what a provider is: pin the hashes where the source can be reached, with \"pravo providers lock --platforms %s\", and commit %s", src.Display(), ver, mirror.Display(), LockFileName, plat, plat, LockFileName)
	}
	if m.Registry.RequireSigned() && e.Hashes[SignerKey] == "" {
		return fmt.Errorf("provider %s v%s is read from the mirror %s and PRAVO_REQUIRE_SIGNED is set, but %s pins no signing key for it: it was locked from a source that does not sign", src.Display(), ver, mirror.Display(), LockFileName)
	}
	return nil
}

// SignerKey is the key in the hashes of a lock entry that holds the fingerprint
// of the key that signed the checksum list of the version. A registry that later
// signs with another key, or stops signing, is refused. An older pravo ignores it.
const SignerKey = "signer"

// BinaryHashKey is the key in the hashes of a lock entry that holds the digest of
// the unpacked executable for a platform. The hash of the archive cannot be compared
// with a provider that is already on disk, in $PRAVO_HOME or in a plugin cache,
// and a cache that other jobs can write to is a place to plant code. An older pravo
// reads the file and ignores the key.
func BinaryHashKey(plat string) string { return "binary:" + plat }

// checkBinary compares the executable of rp with the digest that the lock file
// holds for it, and takes the digest for the lock when it holds none and the
// command may write it (one that installs). A command other than init leaves the
// comparison to verifyBinary, which runs before the provider is started: the
// executable of a large provider is most of a gigabyte, and a command that
// starts no provider (one that takes the schema from the cache and reads no
// resource) does not read it to run nothing of it.
func (m *Providers) checkBinary(lock *Lock, rp *ResolvedProvider, install bool) error {
	if rp.Path == "" || rp.Path == "(replay)" || rp.Req.Path != "" {
		return nil
	}
	plat := registry.CurrentPlatform().String()
	var want string
	if e, ok := lock.Providers[rp.Req.Source.String()]; ok && e.Version == rp.Version {
		want = e.Hashes[BinaryHashKey(plat)]
	}
	rp.pinnedBinary = want
	rp.digest = m.digestOf(rp.Path)
	if m.Init {
		if err := rp.verifyBinary(); err != nil {
			return err
		}
	}
	if install && want == "" {
		sum, err := rp.digest()
		if err != nil {
			return fmt.Errorf("provider %s v%s: reading %s: %w", rp.Req.Source.Display(), rp.Version, rp.Path, err)
		}
		rp.BinaryHash, rp.recordBinary = sum, true
	}
	return nil
}

// digestOf returns what gives the digest of the executable at path. The file is
// read once, by whoever asks first; the others wait for the answer.
func (m *Providers) digestOf(path string) func() (string, error) {
	d, ok := m.digests[path]
	if !ok {
		d = sync.OnceValues(func() (string, error) { return hashFile(path) })
		m.digests[path] = d
	}
	return d
}

// ReadAhead starts reading the installed executables that lock pins, for a command
// that is about to load the state and will then most likely start the providers.
// An executable is still compared before it is run (verifyBinary), which waits for
// the read. It is called before Resolve.
func (m *Providers) ReadAhead(lock *Lock) {
	if m.recording().Replaying() {
		return
	}
	key := BinaryHashKey(registry.CurrentPlatform().String())
	for _, req := range m.Root.Providers {
		e, ok := lock.Providers[req.Source.String()]
		if !ok || e.Hashes[key] == "" || req.Path != "" {
			continue
		}
		if p, ok := m.Registry.FindInstalled(req.Source, e.Version); ok {
			read := m.digestOf(p)
			go func() { _, _ = read() }()
		}
	}
}

// verifyBinary compares the executable of r with the digest that the lock file
// pins for it, once. It is called before the executable is run.
func (r *ResolvedProvider) verifyBinary() error {
	want := r.pinnedBinary
	if want == "" {
		return nil
	}
	sum, err := r.digest()
	if err != nil {
		return fmt.Errorf("provider %s v%s: reading %s: %w", r.Req.Source.Display(), r.Version, r.Path, err)
	}
	if want != sum {
		plat := registry.CurrentPlatform().String()
		return fmt.Errorf("provider %s v%s: the executable %s has the digest %s, but %s pins %s for %s. It was changed after it was installed, or another tool put a different build in the plugin cache. Remove the file to install it again, or, if the change is expected, remove the %q line from the lock file and run \"pravo init\"", r.Req.Source.Display(), r.Version, r.Path, sum, LockFileName, want, plat, BinaryHashKey(plat))
	}
	r.BinaryHash, r.pinnedBinary = sum, ""
	return nil
}

// hashFile is the digest of a file. A test counts its calls.
var hashFile = fileSHA256

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

func satisfies(ver, constraint string) bool {
	v, err := version.NewVersion(ver)
	if err != nil {
		return false
	}
	c, err := version.NewConstraint(constraint)
	if err != nil {
		return false
	}
	return c.Check(v)
}

// UpdateLock records the resolved versions into lock.
func (m *Providers) UpdateLock(lock *Lock) {
	for _, rp := range m.Resolved {
		if rp.Req.Path != "" || rp.Reattached() {
			continue
		}
		key := rp.Req.Source.String()
		e := lock.Providers[key]
		if e == nil || e.Version != rp.Version {
			e = &LockEntry{Version: rp.Version}
			lock.Providers[key] = e
		}
		e.Constraints = rp.Req.Version
		if rp.recordSigner && rp.Signer != "" {
			if e.Hashes == nil {
				e.Hashes = map[string]string{}
			}
			e.Hashes[SignerKey] = rp.Signer
		}
		if rp.recordBinary && rp.BinaryHash != "" {
			if e.Hashes == nil {
				e.Hashes = map[string]string{}
			}
			e.Hashes[BinaryHashKey(registry.CurrentPlatform().String())] = rp.BinaryHash
		}
		if rp.Hash != "" {
			if e.Hashes == nil {
				e.Hashes = map[string]string{}
			}
			if _, ok := e.Hashes[registry.CurrentPlatform().String()]; !ok {
				e.Hashes[registry.CurrentPlatform().String()] = rp.Hash
			}
		}
	}
}

// Schema returns the provider schema for a local name, using the on-disk
// cache when possible.
func (m *Providers) Schema(ctx context.Context, local string) (*schema.ProviderSchema, error) {
	m.mu.Lock()
	if s, ok := m.schemas[local]; ok {
		m.mu.Unlock()
		return s, nil
	}
	m.mu.Unlock()
	ctx, end := setup(ctx, "load schema "+local, attribute.String("pravo.provider", local))
	s, err := m.loadSchema(ctx, local)
	end(err)
	return s, err
}

func (m *Providers) loadSchema(ctx context.Context, local string) (*schema.ProviderSchema, error) {
	rp, ok := m.Resolved[local]
	if !ok {
		return nil, fmt.Errorf("provider %q is not resolved", local)
	}
	var packPath string
	// Recording and replaying must go through the provider interface: the
	// on-disk schema cache would hide GetSchema from the recorder.
	rec := m.recording()
	useCache := rec.Record == "" && !rec.Replaying()
	if !rp.Reattached() && useCache {
		packPath = m.Registry.SchemaPackPath(rp.Req.Source, rp.Version)
	}
	// A provider from a path is asked every run: its binary can change without
	// its version changing. Its schema is still written to the cache, as "dev",
	// for the viewer, which never starts a provider and reads only the cache.
	if rp.Req.Path == "" && packPath != "" {
		jsonPath := m.Registry.SchemaCachePath(rp.Req.Source, rp.Version)
		began := time.Now()
		// The pack is opened and its types are read when they are first asked for.
		// A cache that does not say whether the provider needs the call when it starts
		// is one of an earlier pravo: init, which readies the providers, asks again.
		if s, err := schema.OpenPack(packPath); err == nil && (s.Call != "" || !m.Init) {
			plog.Debug(ctx, "schema from the cache", "provider", local, "path", packPath, "took", time.Since(began).Round(time.Millisecond))
			m.mu.Lock()
			m.schemas[local] = s
			m.mu.Unlock()
			return s, nil
		}
		// A cache that an earlier pravo wrote is a JSON file. It is read whole, and
		// written as a pack so that the next run does not.
		if data, err := os.ReadFile(jsonPath); err == nil {
			if s, err := schema.Unmarshal(data); err == nil && (s.Call != "" || !m.Init) {
				plog.Debug(ctx, "schema from the cache", "provider", local, "path", jsonPath, "bytes", len(data), "took", time.Since(began).Round(time.Millisecond))
				writePack(packPath, s)
				m.mu.Lock()
				m.schemas[local] = s
				m.mu.Unlock()
				return s, nil
			}
		}
	}
	p, err := m.start(ctx, local, rp)
	if err != nil {
		return nil, err
	}
	defer p.Close()
	s, diags, err := p.GetSchema(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetching schema of provider %s: %w", local, err)
	}
	if err := diags.Err(); err != nil {
		return nil, fmt.Errorf("fetching schema of provider %s: %w", local, err)
	}
	s.Sort()
	if packPath != "" {
		writePack(packPath, s)
	}
	m.mu.Lock()
	m.schemas[local] = s
	m.mu.Unlock()
	return s, nil
}

// Schemas fetches schemas for all resolved providers.
func (m *Providers) Schemas(ctx context.Context) (map[string]*schema.ProviderSchema, error) {
	out := map[string]*schema.ProviderSchema{}
	for local := range m.Resolved {
		m.step(local, "stage", "schema")
		s, err := m.Schema(ctx, local)
		if err != nil {
			return nil, err
		}
		out[local] = s
	}
	return out, nil
}

// instance returns the running process for a provider key, starting it if
// needed, without configuring it.
func (m *Providers) instance(ctx context.Context, key string) (*instance, error) {
	local := config.LocalName(key)
	waiting := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	// A task that comes while another starts a provider waits here, for any provider.
	telemetry.Waited(ctx, "wait for a provider to start", waiting, attribute.String("pravo.provider", local))
	inst, ok := m.instances[key]
	if ok {
		return inst, nil
	}
	rp, ok := m.Resolved[local]
	if !ok {
		return nil, fmt.Errorf("provider %q is not resolved", local)
	}
	p, err := m.start(ctx, key, rp)
	if err != nil {
		return nil, err
	}
	plugin.SetInstance(p, m.instanceName(key))
	if m.asksSchema(local, rp) {
		// The reply is used only for whether the call was needed: a cache that does not
		// say it is written again.
		s, diags, err := p.GetSchema(ctx)
		if known := m.schemas[local]; err == nil && diags.Err() == nil && known != nil && known.Call == "" && m.recording().Record == "" {
			s.Sort()
			writePack(m.Registry.SchemaPackPath(rp.Req.Source, rp.Version), s)
		}
	}
	plog.Debug(ctx, "provider started", "provider", key, "version", rp.Version, "path", rp.Path)
	inst = &instance{p: m.guard(p, local), key: key, reattached: rp.Reattached()}
	m.instances[key] = inst
	return inst, nil
}

// asksSchema reports whether a provider that was just started is asked for its
// schema although pravo has it. One built on the older plugin framework only learns
// its resource types from a GetProviderSchema call on its own process, and without
// it "Resource Type Not Found" follows. A provider that does not need the call says
// so in its schema and is spared it, as OpenTofu spares it: the reply of a large one
// is tens of megabytes. m.mu is held.
func (m *Providers) asksSchema(local string, rp *ResolvedProvider) bool {
	if m.launch != nil || rp.Reattached() || m.recording().Replaying() {
		return false
	}
	known := m.schemas[local]
	return known == nil || known.Call != schema.CallOptional
}

// guard returns p as a provider whose answers hold no write-only value.
func (m *Providers) guard(p plugin.Provider, local string) plugin.Provider {
	return &writeOnlyGuard{Provider: p, readOnly: m.Root != nil && m.Root.Mode.Reads(), block: func(ctx context.Context, typ string) (*schema.Block, error) {
		ps, err := m.Schema(ctx, local)
		if err != nil {
			return nil, err
		}
		if s := ps.Resource(typ); s != nil {
			return s.Block, nil
		}
		return nil, nil
	}}
}

// start launches a provider binary, or in replay mode serves recordings
// without one, and applies recording when requested.
func (m *Providers) start(ctx context.Context, key string, rp *ResolvedProvider) (plugin.Provider, error) {
	local := config.LocalName(key)
	_, end := setup(ctx, "start provider "+local, attribute.String("pravo.provider", local), attribute.String("pravo.provider.version", rp.Version))
	// The executable is compared with the digest of the lock file before it runs.
	err := rp.verifyBinary()
	var p plugin.Provider
	if err == nil {
		p, err = m.startProvider(key, rp)
	}
	end(err)
	return p, err
}

func (m *Providers) startProvider(key string, rp *ResolvedProvider) (plugin.Provider, error) {
	local := config.LocalName(key)
	if m.launch != nil {
		return m.launch(local, rp)
	}
	rec := m.recording()
	if rec.Replaying() {
		return plugin.Wrap(nil, local, rec)
	}
	if mode := m.sandboxMode(); mode != "" && !rp.Reattached() {
		return m.startSandboxed(key, rp, mode)
	}
	var p plugin.Provider
	var err error
	var capture *netcap.Capture
	if rp.Reattached() {
		p, err = plugin.Reattach(*rp.Reattach, plugin.Logger(m.Env.Get("PRAVO_LOG")))
	} else {
		var extra []string
		if netcap.Enabled() {
			// A capture that cannot start is no reason to stop the run: the provider goes without one.
			if capture, err = netcap.New(m.Env); err == nil {
				extra = capture.Env()
			} else {
				capture = nil
			}
		}
		p, err = plugin.StartWith(rp.Path, plugin.Logger(m.Env.Get("PRAVO_LOG")), m.Env, extra)
		if err != nil && capture != nil {
			capture.Close()
		}
	}
	if err != nil {
		return nil, err
	}
	w, err := plugin.Wrap(p, local, rec)
	if capture != nil {
		if err != nil {
			capture.Close()
		} else {
			plugin.AttachCapture(w, capture)
		}
	}
	return w, err
}

// Unconfigured returns a running provider without configuring it, which is
// all a provider-defined function needs.
func (m *Providers) Unconfigured(ctx context.Context, key string) (plugin.Provider, error) {
	inst, err := m.instance(ctx, key)
	if err != nil {
		return nil, err
	}
	return inst.p, nil
}

// Provider returns a running, configured provider for the given key
// ("aws" or "aws.west"), starting and configuring it on first use.
func (m *Providers) Provider(ctx context.Context, key string) (plugin.Provider, error) {
	local := config.LocalName(key)
	inst, err := m.instance(ctx, key)
	if err != nil {
		return nil, err
	}

	waiting := time.Now()
	inst.mu.Lock()
	defer inst.mu.Unlock()
	telemetry.Waited(ctx, "wait for provider "+key+" to be configured", waiting, attribute.String("pravo.provider", local))
	if inst.cfg {
		// Another provider may be recording its configuration just now.
		m.mu.Lock()
		err := m.configured[key]
		m.mu.Unlock()
		return inst.p, err
	}
	inst.cfg = true
	plog.Debug(ctx, "configuring provider", "provider", key)
	cctx, end := setup(ctx, "configure provider "+key, attribute.String("pravo.provider", local), attribute.String("pravo.provider.instance", m.instanceName(key)))
	err = m.configure(cctx, inst, local)
	end(err)
	m.mu.Lock()
	m.configured[key] = err
	m.mu.Unlock()
	return inst.p, err
}

func (m *Providers) configure(ctx context.Context, inst *instance, local string) error {
	s, err := m.Schema(ctx, local)
	if err != nil {
		return err
	}
	var cfg tftypes.Value
	if m.ConfigConvert != nil {
		var err error
		cfg, err = m.ConfigConvert(inst.key, s.Provider.Block)
		if err != nil {
			return fmt.Errorf("provider %s configuration: %w", inst.key, err)
		}
	} else {
		cv := m.ConfigValue.LookupPath(cue.MakePath(cue.Str("provider"), cue.Str(inst.key)))
		conv := &convert.Converter{AllowEphemeral: true}
		cfg = conv.Block("provider."+inst.key, s.Provider.Block, cv)
		if !cv.Exists() {
			cfg = conv.Block("provider."+inst.key, s.Provider.Block, m.Root.Ctx.CompileString("{}"))
		}
		if err := conv.Err(); err != nil {
			return fmt.Errorf("provider %s configuration: %w", inst.key, err)
		}
	}
	diags, err := inst.p.ValidateProviderConfig(ctx, cfg)
	if err != nil {
		return fmt.Errorf("validating provider %s configuration: %w", inst.key, err)
	}
	if err := diags.Err(); err != nil {
		return fmt.Errorf("provider %s configuration is invalid: %w", inst.key, err)
	}
	inst.partial = !cfg.IsFullyKnown()
	diags, err = inst.p.Configure(ctx, cfg)
	if err != nil {
		return fmt.Errorf("configuring provider %s: %w", inst.key, err)
	}
	if err := diags.Err(); err != nil {
		if hint := state.AWSSourceProfileHintFromText(err.Error()); hint != "" {
			return fmt.Errorf("configuring provider %s: %w\n  %s", inst.key, err, hint)
		}
		return fmt.Errorf("configuring provider %s: %w", inst.key, err)
	}
	return nil
}

// StopAll asks every provider that pravo started to stop what it is doing, as
// an interrupt does. A provider stops the calls it is serving and returns the
// state it had reached. A provider that pravo reattached to is left alone, as
// Close leaves it: a stop can leave a provider unable to serve the next call, and
// it is not pravo's to end.
func (m *Providers) StopAll(ctx context.Context) {
	m.mu.Lock()
	var started []*instance
	for _, inst := range m.instances {
		if !inst.reattached {
			started = append(started, inst)
		}
	}
	m.mu.Unlock()
	var wg sync.WaitGroup
	for _, inst := range started {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = inst.p.Stop(ctx)
		}()
	}
	wg.Wait()
}

// Close stops all provider processes.
// DropPartial stops each provider that was configured with a value that was not known
// yet, so that the next use starts it again and configures it with what is known by
// then. A provider that pravo reattached to is not its to stop: it is configured again
// in place.
func (m *Providers) DropPartial() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, inst := range m.instances {
		inst.mu.Lock()
		partial := inst.partial
		if partial && inst.reattached {
			inst.cfg, inst.partial = false, false
		}
		inst.mu.Unlock()
		if !partial {
			continue
		}
		delete(m.configured, key)
		if inst.reattached {
			continue
		}
		_ = inst.p.Stop(context.Background())
		inst.p.Close()
		delete(m.instances, key)
	}
}

func (m *Providers) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, inst := range m.instances {
		if !inst.reattached {
			// A reattached provider is not ours to stop; closing only drops
			// the connection.
			_ = inst.p.Stop(context.Background())
		}
		inst.p.Close()
	}
	m.instances = map[string]*instance{}
	plugin.CleanupClients()
}

// writePack caches a schema as a pack. A failure only means that the next run
// asks the provider again, so it is not reported. The file is written aside and
// moved into place, so that a run that reads it never sees half of it.
func writePack(path string, s *schema.ProviderSchema) {
	data, err := s.MarshalPack()
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	_ = filelock.WriteFileAtomic(path, data, filelock.AtomicOptions{TempPattern: "%s.tmp*"})
}

// Partial reports whether the provider instance key is running with a
// configuration that had a value not known yet.
func (m *Providers) Partial(key string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	inst := m.instances[key]
	return inst != nil && inst.partial
}

// step tells the view of an init what a provider is doing now.
func (m *Providers) step(local, phase, msg string) {
	if m.Event != nil {
		m.Event(Event{Time: time.Now().UTC(), Kind: "init", Addr: local, Phase: phase, Message: msg, View: true})
	}
}

// pinFound takes for the lock what the source states for this platform, for a provider that was
// found in the provider store, when the lock has no hash for it.
func (m *Providers) pinFound(ctx context.Context, lock *Lock, local string, rp *ResolvedProvider) error {
	req, ver := rp.Req, rp.Version
	plat := registry.CurrentPlatform()
	if e, ok := lock.Providers[req.Source.String()]; !ok || e.Version != ver || e.Hashes[plat.String()] == "" {
		cctx, end := setup(ctx, "checksum provider "+local)
		sum, signer, err := m.Registry.ChecksumSigned(cctx, req.Source, ver, plat)
		end(err)
		if err == nil {
			rp.Hash = "sha256:" + sum
			// What an install would have recorded: the key that signed the list, and the same
			// refusal when the lock file pins another one.
			if want := lock.Providers[req.Source.String()]; want != nil && want.Version == ver && want.Hashes[SignerKey] != "" && want.Hashes[SignerKey] != signer {
				got := signer
				if got == "" {
					got = "no signature"
				}
				return fmt.Errorf("provider %s v%s: the checksum list was signed by %s, but %s pins the key %s. The registry changed its signing key or stopped signing. If that is expected, remove the %q line from the lock file and run \"pravo init\"", req.Source.Display(), ver, got, LockFileName, want.Hashes[SignerKey], SignerKey)
			}
			rp.Signer, rp.recordSigner = signer, signer != ""
		} else {
			plog.Debug(ctx, "the checksum of an installed provider was not recorded", "provider", local, "error", err.Error())
		}
	}
	return nil
}

// downloadView has the bytes of a download go to the view of an init, as the progress of the row of local.
func (m *Providers) downloadView(ctx context.Context, local string) context.Context {
	if m.Event == nil {
		return ctx
	}
	return registry.WithDownloadProgress(ctx, func(got, size int64) {
		m.Event(Event{Kind: "init", Addr: local, Phase: "progress", Bytes: got, Size: max(size, 0), View: true})
	})
}
