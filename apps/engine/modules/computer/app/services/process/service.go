// Package process holds the connector process operations of one root (Start,
// Read, List, Input, Cancel, Audit, Details and Drain): Service admits each
// attempt on the root's shared operation ledger and gives it its own command
// of the process engine, which it reaches through a port.
package process

import (
	"context"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/output"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Dependencies are the ports of the connector process operations.
// Without the Ledger, the Journal, Claim, Clock, Timers, Engine or Valid every
// operation refuses. A drain needs the Ledger alone.
type Dependencies struct {
	// Ledger is the root's operation ledger for process attempts.
	Ledger repo.Ledger[*Attempt]
	// Claim claims an operation ID in the root's one claim set. It is never
	// called with the ledger Gate held.
	Claim func(string) error
	// OwnerID, ComputerID and ProfileID are the root's identity.
	OwnerID, ComputerID, ProfileID string
	// Journal reserves each process, keeps its published result and reads
	// released output back.
	Journal repo.ProcessJournal
	// Observe selects the fixed physical workspace observer of an original
	// seal, for a cold read.
	Observe func(processdomain.Seal) (client.ObservationWorkspace, error)
	Clock   port.Clock
	Timers  client.Timers
	// Engine is the engine of each command.
	Engine capability.ProcessEngine
	// Lifetime is the backend lifetime: collection and publication of an
	// original child outlive every request.
	Lifetime context.Context
	// Filter projects audit text; nil makes audit text unavailable.
	Filter output.Filter
	// Codec measures audit details; nil withholds every text.
	Codec client.AuditCodec
	// Slots bounds the audit workers shared by command and terminal
	// projection.
	Slots chan struct{}
	// Valid accepts an operation or handle identifier.
	Valid func(string) bool
	// Retirement is the refusal a failed drain leaves on the ledger.
	Retirement func() error
}

// Service is the connector process operations over one root's ledger.
type Service struct{ d Dependencies }

// New returns the operations over d.
func New(d Dependencies) *Service { return &Service{d: d} }

// Slotted is the operations on one live slot. It is made for one request and
// never stored: the slot and the shell are what composition serves, never what a
// caller names.
type Slotted struct {
	c    *Service
	slot capability.Slot
	// selected is the qualified shell producer of Shell, nil for none.
	selected capability.ShellSelection
}

// For binds the slot and the shell the operations of one request run on.
func For(c *Service, slot capability.Slot, selected capability.ShellSelection) Slotted {
	return Slotted{c: c, slot: slot, selected: selected}
}

// ready reports the operations' own ports.
func (c *Service) ready() bool {
	return c != nil && c.d.Ledger != nil && c.d.Journal != nil && c.d.Claim != nil && c.d.Clock != nil && c.d.Timers != nil && c.d.Engine != nil && c.d.Valid != nil
}

// slot reports a ready slot of this root.
func (c *Service) slot(slot capability.Slot) bool {
	return c.ready() && slot != nil && slot.Ready() && identifier(slot.ConnectionID()) && slot.Host().ProfileID == c.d.ProfileID
}

func (c *Service) valid(id string) bool { return c != nil && c.d.Valid != nil && c.d.Valid(id) }

func identifier(v string) bool { return processdomain.Identifier(v) }

func refuse(code string) error { return &processdomain.Failure{Code: code} }

func uncertain() error { return &processdomain.Failure{Code: "PROCESS_OUTCOME_UNKNOWN", Unknown: true} }

// lease admits one READ lease on the slot's route.
func (on Slotted) lease(ctx context.Context) (*readLease, error) {
	c := on.c
	if !c.slot(on.slot) || ctx == nil || ctx.Err() != nil {
		return nil, refuse("PROCESS_UNAVAILABLE")
	}
	generation, err := strconv.ParseUint(on.slot.Publication().Generation, 10, 64)
	if err != nil || generation > 9007199254740991 {
		return nil, refuse("PROCESS_INPUT_INVALID")
	}
	kind := authority.Read
	if on.slot.Commands() == authority.FullCommands {
		kind = capability.FullObservation
	}
	lease, err := on.slot.Admit(ctx, kind)
	if err != nil {
		return nil, err
	}
	if lease == nil {
		return nil, refuse("PROCESS_UNAVAILABLE")
	}
	return &readLease{Execution: lease, scope: processdomain.ReadScope{
		ConnectionID: on.slot.ConnectionID(), Host: on.slot.Host(), OwnerID: c.d.OwnerID, ComputerID: c.d.ComputerID, ComputerGeneration: generation}}, nil
}

// readLease is one admitted READ lease on a live slot with its immutable
// read scope. Its WithSnapshot already enters the current connector's host
// guard through the lease's existing owner; a second nested host guard would
// deadlock.
type readLease struct {
	capability.Execution
	scope processdomain.ReadScope
}

// ConnectorScope is the lease's immutable read scope.
func (l *readLease) ConnectorScope() processdomain.ReadScope { return l.scope }

// fullAccess checks this slot's current authority, independent of the original
// execution. Full covers every folder. No Workspace command uses this shortcut.
func (on Slotted) fullAccess(ctx context.Context, inspect func() error) error {
	lease, err := on.lease(ctx)
	if err != nil {
		return err
	}
	if on.slot.Commands() != authority.FullCommands {
		return refuse("PROCESS_UNAVAILABLE")
	}
	return on.c.d.Engine.Authorize(ctx, lease, inspect)
}

// current refuses with stale unless the slot's host guard is still current.
func current(ctx context.Context, slot capability.Slot, stale error) error {
	return slot.Current(ctx, func(current bool) error {
		if !current {
			return stale
		}
		return nil
	})
}
