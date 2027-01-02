package client

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// ProfileSelection is the trusted provider selection a lifetime is bound to.
// Implementations are comparable values: equality is exact selection equality.
type ProfileSelection interface {
	Binding() task.Binding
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
	Open(OpenParams) (ProfileClient, error)
}

type OpenParams struct {
	Selection ProfileSelection
	Grant     func(context.Context, task.Binding) error
	Dispatch  func(context.Context, task.Intent) error
}

// AdmissionStanding is an atomic cell for what the owner of a task's admission
// published last. Neither method waits, also not for the other. It is empty until
// the first Store.
type AdmissionStanding interface {
	FindStanding() *task.Standing
	Store(*task.Standing)
}

// AdmissionStandings makes the empty cell of one owner.
type AdmissionStandings interface {
	New() AdmissionStanding
}

// ProfileFlag is an atomic boolean that never waits for the profile gate.
type ProfileFlag interface {
	Load() bool
	Store(bool)
}

type ProfileFlags interface {
	NewFlag() ProfileFlag
}
