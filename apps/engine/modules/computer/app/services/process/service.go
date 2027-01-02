// Package process holds the connector process operations of one root (Start,
// Read, List, Input and Cancel): each asks the commands' capability for the
// attempt on the root's operation ledger and runs it on its own command of the
// process engine, both reached through ports.
package process

import (
	"context"
	"strconv"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/output"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Deps are the ports of the connector process operations. Without the
// Commands, or while they are not ready, every operation refuses.
type Deps struct {
	// Commands are the attempts on the root's operation ledger.
	Commands capabilityport.Commands
	// Engine is the engine of each command.
	Engine capabilityport.ProcessEngine
	// Identity is the root's.
	Identity func() clientport.ConnectorIdentity
	// Claim claims an operation ID in the root's one claim set.
	Claim func(string) error
	// Observe selects the fixed physical workspace observer of an original
	// seal, for a cold read.
	Observe func(process.Seal) (clientport.ObservationWorkspace, error)
	// Filter projects audit text; nil makes audit text unavailable.
	Filter output.Filter
	Timers clientport.Timers
	// Slots bounds the audit workers shared by command and terminal
	// projection.
	Slots chan struct{}
	// Valid accepts an operation or handle identifier.
	Valid func(string) bool
}

// Service is the connector process operations over one root's commands.
type Service struct {
	d Deps
}

// New returns the operations over d.
func New(d Deps) *Service {
	return &Service{d: d}
}

// Slotted is the operations on one live slot. It is made for one request and
// never stored: the slot and the shell are what composition serves, never what a
// caller names.
type Slotted struct {
	c    *Service
	slot capabilityport.Slot
	// selected is the qualified shell producer of Shell, nil for none.
	selected capabilityport.ShellSelection
}

// For binds the slot and the shell the operations of one request run on.
func For(c *Service, slot capabilityport.Slot, selected capabilityport.ShellSelection) Slotted {
	return Slotted{
		c:        c,
		slot:     slot,
		selected: selected,
	}
}

// slot reports a ready slot of this root.
func (c *Service) slot(slot capabilityport.Slot) bool {
	return c != nil && c.d.Commands != nil && c.d.Commands.Ready() && slot != nil && slot.Ready() && slot.Host().Client.Valid() && identifier(slot.ConnectionID()) && slot.Host().ProfileID == c.d.Identity().ProfileID
}

func (c *Service) valid(id string) bool {
	return c != nil && c.d.Valid != nil && c.d.Valid(id)
}

func identifier(v string) bool {
	return process.Identifier(v)
}

func refuse(code string) error {
	return &domain.ProcessFailure{Code: code}
}

func uncertain() error {
	return &domain.ProcessFailure{
		Code:    "PROCESS_OUTCOME_UNKNOWN",
		Unknown: true,
	}
}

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
		kind = capabilityport.FullObservation
	}
	lease, err := on.slot.Admit(ctx, kind)
	if err != nil {
		return nil, err
	}
	if lease == nil {
		return nil, refuse("PROCESS_UNAVAILABLE")
	}
	identity := c.d.Identity()
	return &readLease{
		Execution: lease,
		scope: process.ReadScope{
			ConnectionID:       on.slot.ConnectionID(),
			Host:               on.slot.Host(),
			OwnerID:            identity.OwnerID,
			ComputerID:         identity.ComputerID,
			ComputerGeneration: generation,
		},
	}, nil
}

// readLease is one admitted READ lease on a live slot with its immutable
// read scope. Its WithSnapshot already enters the current connector's host
// guard through the lease's existing owner; a second nested host guard would
// deadlock.
type readLease struct {
	capabilityport.Execution
	scope process.ReadScope
}

// ConnectorScope is the lease's immutable read scope.
func (l *readLease) ConnectorScope() process.ReadScope { return l.scope }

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
	return on.c.d.Engine.Authorize(ctx, capabilityport.AuthorizeParams{
		Reader:  lease,
		Inspect: inspect,
	})
}

// current refuses with stale unless the slot's host guard is still current.
func current(ctx context.Context, slot capabilityport.Slot, stale error) error {
	return slot.Current(ctx, func(current bool) error {
		if !current {
			return stale
		}
		return nil
	})
}
