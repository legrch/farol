// Package claude publishes what a local Claude may do: the choices of the
// adopted settings document, which narrow every read of the owner's approval.
// The writer of that document drives it, and alone does, inside its turn: Pause
// before a document is saved or adopted, Refresh once one is adopted. Retire
// needs no turn and wins against every exchange.
//
// Locks. The one gate of the Capability is over the change channel alone. It may
// be taken inside the writer's turn; under it no lock is taken and no call is made.
package claude

import (
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Pointer is a fresh atomic pointer supplied by composition.
type Pointer interface {
	Load() *Choices
	CompareAndSwap(*Choices, *Choices) bool
	Store(*Choices)
}

// Deps bind the launch owner to the protected Store and a fresh pointer.
type Deps struct {
	Owner string
	// BuildID is the running build, over which the evidence is judged.
	BuildID string
	Store   capabilityport.OwnerApprovals
	Pointer Pointer
}

// Capability is the one publisher of the local choices.
type Capability struct {
	deps Deps
	// generation is of the saved choice last refreshed. Only the holder of the
	// writer's turn uses it.
	generation uint64
	// gate guards changed.
	gate    gate.Lock
	changed chan struct{}
}

// New composes the publisher. Nothing is published until Refresh.
func New(deps Deps) *Capability {
	return &Capability{
		deps: deps,
		gate: gate.New(),
	}
}
