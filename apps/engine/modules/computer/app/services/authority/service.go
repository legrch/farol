// Package authority owns the holds that the desktop keeps by name: each takes
// the connector's slot as a check does, belongs to the connection that asked and
// ends with it. The change of the authority itself is app/capabilities/authority.
//
// names guards the holds, and is let go before one of them is given back. No
// lock of another owner is taken under it but the slot's own.
package authority

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Status is what became of one command.
type Status = connector.RecordStatus

// The codes of the answers, as the desktop has always spelled them.
const (
	codeTransition = "AUTHORITY_CHANGE_IN_PROGRESS"
	codeRunning    = "CONNECTOR_ALREADY_RUNNING"
)

// gate is a lock held by filling it.
type gate chan struct{}

func (g gate) lock() { g <- struct{}{} }

func (g gate) unlock() { <-g }

// Dependencies are the owners around one change.
type Dependencies struct {
	Records    capability.AuthorityRecords
	Stops      capability.OriginalStops
	Continuity repo.ContinuityCustody
	Lifecycle  capability.ExecutionLifecycle
	// Starts is the owner of the connector's starts and stops. It is composed
	// after this one.
	Starts capability.AuthorityStarts
	// Reservation is the one holder of a change. It is composed before this one.
	Reservation capability.AuthorityReservation
	Session     capability.AuthoritySession
	// Ended hears that a stop was confirmed, and whether it ended a live
	// connector: one with an open session, also where its client had died.
	Ended   func(live bool)
	Desktop capability.Admissions
	// Changes and Folders make what an admitted command of the owner asks for.
	Changes capability.AuthorityChanges
	Folders capability.AuthorityFolders
	// Codex checks what a command names before that is admitted.
	Codex capability.AuthorityCodex
	// Slot is the connector's one task as a check holds it.
	Slot capability.AuthoritySlot
	// Commanded is told as a command of the owner begins, and as it was answered.
	Commanded func(ctx context.Context, answered bool)
	Now       func() time.Time
	// NewID names an original stop, each of its effects and a hold.
	NewID func() string
	// AfterFunc is the context function of that name, injected because this layer
	// may not reach it. It ends a hold with its connection.
	AfterFunc func(context.Context, func()) (stop func() bool)
}

// Service is the one owner of a change of the Computer's authority.
type Service struct {
	deps Dependencies
	// names guards the holds given out by name.
	names gate
	named map[string]*named
}

// New composes the owner. Nothing is read or written.
func New(deps Dependencies) *Service {
	return &Service{deps: deps, names: make(gate, 1), named: map[string]*named{}}
}
