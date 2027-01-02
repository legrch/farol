package process

import (
	"context"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Open captures one already selected operation and its original provenance
// before Dispatch. Trusted root must supply the SAME scope to the reservation
// adapter and here. Callers cannot replace its lease, prepared launch, deadline,
// task/turn or participant on reconnect. There is no setter, restore path, new
// journal or retrospective identity binding.
func (c *Capability) Open(start capabilityport.ProcessStart) (capabilityport.Process, error) {
	selected, original := start.Scope, start.Lease
	if original == nil || !selected.Valid() {
		return nil, fail("PROCESS_INPUT_INVALID", false)
	}
	b := original.Binding()
	if b.OwnerID != selected.OwnerID {
		return nil, authority.Fail("AUTHORITY_OWNER_MISMATCH", "task-grant")
	}
	lease := &connectorExecution{
		Execution: original,
		selected:  selected,
		binding:   b,
		deadline:  original.Deadline(),
	}
	gate, clock := c.d.Gate.NewGate(), c.d.Clock.CurrentClock()
	if !identifier(start.OperationID) || start.Prepared == nil || start.Reservations == nil || gate == nil || clock == nil {
		return nil, fail("PROCESS_INPUT_INVALID", false)
	}
	binding := lease.Binding()
	seal := start.Prepared.Seal()
	deadline := lease.Deadline()
	if !identifier(binding.OwnerID) || !identifier(binding.SessionID) || !identifier(binding.TaskID) || !identifier(binding.ParticipantID) || !identifier(binding.TurnID) || !seal.Valid() || deadline.UnixMilli() <= 0 {
		return nil, fail("PROCESS_INPUT_INVALID", false)
	}
	return &live{
		lease:        lease,
		background:   start.Background,
		prepared:     start.Prepared,
		connector:    selected,
		reservations: start.Reservations,
		gate:         gate,
		clock:        clock,
		intent: process.Intent{
			OperationID: start.OperationID,
			Binding:     binding,
			Seal:        seal,
			Deadline:    deadline,
		},
	}, nil
}

// Bind the original Computer selection to all original execution snapshots.
// This wrapper never admits, renews or changes the captured execution deadline.
type connectorExecution struct {
	capabilityport.Execution
	selected process.ConnectorScope
	binding  authority.Binding
	deadline time.Time
}

func (l *connectorExecution) WithSnapshot(ctx context.Context, params repoport.WithSnapshotParams) error {
	participant := params.ParticipantID
	inspect := params.Inspect

	calls := 0
	var inspected error
	err := l.Execution.WithSnapshot(ctx, repoport.WithSnapshotParams{
		ParticipantID: participant,
		Inspect: func(snapshot authority.Snapshot) error {
			calls++
			p, a := snapshot.Participant, snapshot.Approval
			if calls != 1 || l.Execution.Binding() != l.binding || !l.Execution.Deadline().Equal(l.deadline) {
				inspected = fail("PROCESS_ADMISSION_UNAVAILABLE", false)
			} else if p == nil || a == nil || p.Grant.ComputerID != l.selected.ComputerID || a.ComputerID != l.selected.ComputerID ||
				p.Grant.ComputerGeneration != l.selected.ComputerGeneration || a.Generation != l.selected.ComputerGeneration {
				inspected = authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-policy")
			} else {
				inspected = inspect(snapshot)
			}
			return inspected
		},
	})
	if err != nil {
		return err
	}
	if calls != 1 {
		return fail("PROCESS_ADMISSION_UNAVAILABLE", false)
	}
	return inspected
}
