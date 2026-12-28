package client

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// ProfileSelection is the trusted provider selection a lifetime is bound to.
// Implementations are comparable values: equality is exact selection equality.
type ProfileSelection interface {
	Binding() task.Binding
	// Follows reports whether a follow-up dispatch was independently qualified.
	Follows() bool
}

// ProfileClient is one original lazy provider client: what dispatches and reads one
// exact turn, what looks for the turn of a lost start and what reads evidence.
// Implementations are comparable handles of that exact object, never of its
// selection or an ID.
type ProfileClient interface {
	Provider
	TurnFinder
	EvidenceReader
	// Ended is the last turn the client was told had ended, also after Close, and
	// zero without one. It may wait for a report that is being stored, which asks
	// the grant: never call it under the gate.
	Ended() task.Reference
	Close(context.Context) error
}

// ProfileClients constructs an inert client with its fixed grant and dispatch
// guards. A client may be returned together with an error.
type ProfileClients interface {
	Open(ProfileSelection, func(context.Context, task.Binding) error, func(context.Context, task.Intent) error) (ProfileClient, error)
}

// ProfileGate serializes retained state. Production supplies a mutex.
type ProfileGate interface {
	Lock()
	Unlock()
}

// ProfileFlag is the closed state, which is read without the gate.
type ProfileFlag interface {
	Load() bool
	Store(bool)
}

// ProfileAuthority is the parent-independent part of Authority, which stays
// fixed across the follow-up turns of one selection.
type ProfileAuthority interface {
	Resolve(context.Context, task.Selection) (task.Binding, error)
	Recheck(context.Context, task.Binding) error
}

// ProfileOrigin names the profile, backend and owner a publication was
// published by. Task only compares it with its own lifetime; the zero value is
// no lifetime's.
type ProfileOrigin struct{ ProfileID, BackendGeneration, OwnerID string }

// ProfilePublication is a live publication a current selection follows. Every
// read of it asks available first.
type ProfilePublication interface {
	Follow(ctx context.Context, available func(context.Context) error) (ProfileSelection, func() (ProfileAuthority, error), error)
}

// ProfileSeal is one observation of the publication a selected read is claimed
// from. Source, Snapshot and Selected are comparable and together seal the slot.
type ProfileSeal struct {
	Selection                  ProfileSelection
	Source, Snapshot, Selected any
	// Authority builds the fresh check over the sealed snapshot. The fence
	// refuses a withdrawn lifetime around every current read.
	Authority func(fence func(context.Context) error) (func(context.Context, task.Binding) error, error)
	// Reader composes the one sealed reader over the retained original client.
	Reader func(ProfileClient, func(context.Context, task.Binding) error) (any, error)
}

// ProfileSource reads an existing publication once per call.
type ProfileSource interface {
	Seal(context.Context) (ProfileSeal, error)
}
