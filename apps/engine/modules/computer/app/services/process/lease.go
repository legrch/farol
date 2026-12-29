package process

import (
	"context"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// LeaseQuery admits one READ lease on the slot.
type LeaseQuery struct{}

// LeaseResult is the admitted READ lease.
type LeaseResult struct{ Lease *ReadLease }

// Lease admits one READ lease on the slot's route.
func (on Slotted) Lease(ctx context.Context, _ LeaseQuery) (*LeaseResult, error) {
	c := on.c
	if !c.slot(on.slot) || ctx == nil || ctx.Err() != nil {
		return nil, refuse("PROCESS_UNAVAILABLE")
	}
	generation, err := strconv.ParseUint(on.slot.Publication().Generation, 10, 64)
	if err != nil || generation > 9007199254740991 {
		return nil, refuse("PROCESS_INPUT_INVALID")
	}
	lease, err := on.slot.Admit(ctx, authority.Read)
	if err != nil {
		return nil, err
	}
	return &LeaseResult{Lease: &ReadLease{Execution: lease, scope: ConnectorReadScope{
		Host: on.slot.Host(), OwnerID: c.d.OwnerID, ComputerID: c.d.ComputerID, ComputerGeneration: generation}}}, nil
}

// ReadLease is one admitted READ lease on a live slot with its immutable
// read scope. Its WithSnapshot already enters the current connector's host
// guard through the lease's existing owner; a second nested host guard would
// deadlock.
type ReadLease struct {
	Execution
	scope ConnectorReadScope
}

// ConnectorScope is the lease's immutable read scope.
func (l *ReadLease) ConnectorScope() ConnectorReadScope { return l.scope }
