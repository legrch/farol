package process

import (
	"context"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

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
