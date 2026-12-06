package pravo

import (
	"context"
	"os"

	"github.com/pravo-systems/pravo/internal/config"
	"github.com/pravo-systems/pravo/internal/engine"
	"github.com/pravo-systems/pravo/internal/env"
	"github.com/pravo-systems/pravo/internal/state"
)

// StoreOptions say how OpenStore opens the state of a root.
type StoreOptions struct {
	// Write opens the state for a command that changes it. Without it the state is
	// open for reading: a location that holds none reads as an empty state and
	// nothing is created or changed.
	Write bool
	// Overlay keeps what the store writes in memory, except the stored plans, for a
	// caller that may read the state and not change it. It needs Write.
	Overlay bool
	// Identity is the key of a reader, for a state that is sealed. Nil opens a sealed
	// state locked: it lists addresses and revisions and returns no value.
	Identity *Identity
	// Choose picks the identity from the readers of a sealed state when Identity is
	// nil, without opening the state first to see them. An error opens it locked.
	Choose func(readers []ReaderPublic) (*Identity, error)
	// Backend, when set, keeps the state in place of the location that the settings
	// of the root name; their state block is not consulted. The store treats it like
	// a remote one: it is opened for reading without any write reaching it, a write
	// opens it with CheckConditions, and Overlay keeps writes in memory. See the
	// comment at the top of backend.go for what a Backend is trusted with.
	Backend Backend
	// Env is the environment the credentials of a remote store come from
	// (AWS_SESSION_TOKEN, PRAVO_STATE_TOKEN).
	Env Env
	// CheckConditions, when set, is called with the remote backend of a store that is
	// opened for writing, to see that it honours the conditional requests the locks
	// rest on. Its error stops the open.
	CheckConditions func(ctx context.Context, b Backend) error
	// OnOpened, when set, is called with who a remote store is opened as, when its backend
	// can say (Identified) and the settings name an account.
	OnOpened func(OpenedAs)
	// Warn receives the warnings of the store, such as the end of a transaction that
	// could not be signed. Nil drops them.
	Warn func(msg string)
}

// OpenStore opens the state that the settings of root name: a directory, a
// bucket or a server. It does no more than that: whether a sealed state needs
// a key, and which readers a repository expects, is for the caller to judge from
// the store it gets back (Store.Locked, Store.Protection).
func OpenStore(ctx context.Context, root *Root, o StoreOptions) (*Store, error) {
	st, err := openStore(ctx, root, o)
	if st != nil && o.Warn != nil {
		st.SetWarn(o.Warn)
	}
	return st, err
}

func openStore(ctx context.Context, root *config.Root, o StoreOptions) (*state.Store, error) {
	so := state.Options{Identity: o.Identity}
	if o.Choose != nil {
		so.Choose = func(p state.Protection) (*Identity, error) { return o.Choose(CurrentReaders(p)) }
	}
	switch {
	case o.Backend != nil || root.State.Remote():
		b := o.Backend
		if b == nil {
			var err error
			open := LookBackend
			if o.Write {
				open = RemoteBackend
			}
			if b, err = open(ctx, root, o.Env); err != nil {
				return nil, err
			}
		}
		if id, ok := b.(Identified); ok && o.OnOpened != nil {
			if who, err := id.Identity(ctx); err == nil {
				o.OnOpened(who)
			}
		}
		if o.Write {
			if o.CheckConditions != nil {
				if err := o.CheckConditions(ctx, b); err != nil {
					return nil, err
				}
			}
			if o.Overlay {
				b = state.OverlayBackend(b, "plans")
			}
		} else {
			b = state.ReadOnly(b)
		}
		return state.OpenBackendWith(ctx, b, so)
	case o.Write && o.Overlay:
		return state.OpenBackendWith(ctx, state.OverlayBackend(&state.LocalBackend{Dir: root.StateFile()}, "plans"), so)
	case o.Write:
		return state.OpenWithContext(ctx, root.StateFile(), so)
	}
	path := root.StateFile()
	if fi, err := os.Stat(path); err == nil && !fi.IsDir() {
		return state.Open(path) // says that the path is a file
	}
	return state.OpenBackendWith(ctx, state.ReadOnly(&state.LocalBackend{Dir: path}), so)
}

// RemoteBackend opens the bucket or the server that the root keeps its state on.
// The credentials the settings leave out come from env.
func RemoteBackend(ctx context.Context, root *Root, e env.Env) (Backend, error) {
	return engine.RemoteBackend(ctx, root.State, e)
}

// LookBackend is RemoteBackend for a state that is only read: with $settings.state.account
// set and the shell signed in to another account, it is opened with a profile of that
// account on this machine. A command that changes anything uses RemoteBackend, which uses
// the credentials of the shell and refuses when they are in another account.
func LookBackend(ctx context.Context, root *Root, e env.Env) (Backend, error) {
	return engine.LookBackend(ctx, root.State, e)
}

// ReadOnlyBackend wraps a backend so that it refuses every write. The one
// exception is its metadata: the store writes meta.json when the location has
// none, and that write is kept in memory so that an empty location reads as an
// empty state.
func ReadOnlyBackend(b Backend) Backend { return state.ReadOnly(b) }
