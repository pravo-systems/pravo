package pravo

import (
	"github.com/pravo-systems/pravo/internal/config"
	"github.com/pravo-systems/pravo/internal/engine"
	"github.com/pravo-systems/pravo/internal/env"
	"github.com/pravo-systems/pravo/internal/protect"
	"github.com/pravo-systems/pravo/internal/schema"
	"github.com/pravo-systems/pravo/internal/state"
)

// Types of the engine, under the names this package gives them. See the package
// documentation: they are aliases for now.
type (
	// Env is the environment a run sees. See NewEnv.
	Env = env.Env
	// Root is a specification as loaded: its resources, providers, outputs, state settings.
	Root = config.Root

	// Mode is what a run may do through the providers; see Config.Mode.
	Mode = config.Mode
	// Store is the state.
	Store = state.Store
	// Snapshot is the whole graph of a state as one document.
	Snapshot = state.Snapshot
	// Backend is where a state is kept.
	Backend = state.Backend
	// TimedReader is what a Backend implements as well when its store stamps each object
	// with the time of its last write and can tell its own time: the age of a lock is then
	// counted on the clock of the store, and a machine whose clock is wrong neither takes
	// over a lock that is held nor holds one that others take for abandoned.
	TimedReader = state.TimedReader
	// Identified is what a Backend implements as well when it can say who it is opened as
	// (an account, a role, where the credentials come from).
	Identified = state.Identified
	// OpenedAs is who a Backend is opened as.
	OpenedAs = state.Identity
	// StoreTime is the two times a TimedReader gives with an object.
	StoreTime = state.StoreTime
	// Engine plans and applies.
	Engine = engine.Engine
	// EngineOptions are the options of an Engine.
	EngineOptions = engine.Options
	// Plan is what an Engine computed: the changes to make.
	Plan = engine.Plan
	// ApplyResult is what an apply did.
	ApplyResult = engine.ApplyResult
	// Event is a step of a run, for a program that follows it.
	Event = engine.Event
	// View is the document of a plan, the one "pravo plan --json" prints.
	View = engine.View
	// Lock is the lock file: the providers and modules the specification was resolved to.
	Lock = engine.Lock
	// Providers manages the provider processes of a run.
	Providers = engine.Providers
	// ProviderSchema is the schema a provider declares.
	ProviderSchema = schema.ProviderSchema
	// PlanStore is the stored plans of a state.
	PlanStore = engine.PlanStore
	// PlanMeta describes a stored plan: who made it, when, what it changes.
	PlanMeta = engine.PlanMeta
	// PlanTouch is a change of a plan: what it does to which resource.
	PlanTouch = engine.PlanTouch
	// PlanEntry is a stored plan with its status and what was applied from it.
	PlanEntry = engine.PlanEntry
	// PlanFile is a plan as saved: the plan with what is needed to check it before it is applied.
	PlanFile = engine.PlanFile
	// SkippedPlan is a stored plan that could not be read.
	SkippedPlan = engine.SkippedPlan
	// Overlap is a stored plan that changes the same resources as another plan.
	Overlap = engine.Overlap
	// GCItem is a stored plan a collection removed or kept.
	GCItem = engine.GCItem
	// Discovery is a discovery rule of the specification.
	Discovery = config.Discovery
	// DiscoveryReport sets the runs of the discoveries against the records of the state.
	DiscoveryReport = engine.DiscoveryReport
	// Identity is the key of a reader of a sealed state.
	Identity = protect.Identity
	// ReaderPublic is the public part of the key of a reader of a sealed state.
	ReaderPublic = protect.ReaderPublic
)

// NewEnv returns the environment of the given NAME=value entries, as
// os.Environ lists them.
func NewEnv(environ []string) Env { return env.New(environ) }

// EnvMap returns the environment of a map of names to values.
func EnvMap(vars map[string]string) Env { return env.Map(vars) }

// OSEnv is the environment of this process. A program that wants the run to see
// the environment it runs in says so with it; this package never reads it on its
// own.
func OSEnv() Env { return env.OS() }

// The two modes of a run.
const (
	ModeRead  = config.ModeRead
	ModeWrite = config.ModeWrite
)
