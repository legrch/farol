package profile

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// recheckDispatch is the client's immutable hook at its physical write boundary.
// It checks the same durable pending operation, current Task route and the caller
// of the one operation after provider waits; reads grant no fresh admission.
func (c *Capability) recheckDispatch(ctx context.Context, intent task.Intent, selectedClient *bound) error {
	if err := c.available(ctx); err != nil {
		return err
	}
	a := intent.Admission
	scope := task.CurrentBinding{OwnerID: a.OwnerID, SessionID: a.SessionID, TaskID: a.TaskID, TaskEpoch: a.TaskEpoch, ParticipantID: a.ParticipantID, TurnID: a.TurnID}
	c.d.Gate.Lock()
	record := c.tasks[intent.TaskID]
	if record == nil || record.selection.Binding() != intent.Binding || intent.Parent != (task.Parent{}) || !a.Valid() || a.TaskID != intent.TaskID || !record.dispatches(intent, selectedClient, scope) {
		c.d.Gate.Unlock()
		return domain.ErrIdentity
	}
	selected, ok := record.turns[scope]
	var sent client.ProfileFlag
	if record.served.operation == intent.OperationID {
		sent = record.served.sent
	}
	c.d.Gate.Unlock()
	if !ok {
		return domain.ErrIdentity
	}
	operation, err := selected.route.Lookup(ctx, intent.OperationID)
	if err != nil {
		return err
	}
	if operation == nil || operation.Settled || operation.Intent != intent {
		return domain.ErrUnknown
	}
	if intent.Action == task.Message || intent.Action == task.Cancel {
		// Steer and stop control the existing running dispatch, never a newly
		// selected turn. A matching pending intent alone cannot refresh its active
		// target. Admitting a stop has already revoked the turn's admission.
		state := task.AdmissionActive
		if intent.Action == task.Cancel {
			state = task.AdmissionRevoked
		}
		snapshot, readErr := selected.route.Read(ctx, intent.TaskID)
		if readErr != nil {
			return readErr
		}
		if snapshot == nil || snapshot.Pending != intent.OperationID || snapshot.Task.ID() != intent.TaskID || snapshot.Task.Binding() != intent.Binding || snapshot.Task.Parent() != intent.Parent || snapshot.Task.Reference() != intent.Expected || !intent.Expected.Complete(task.Codex) || snapshot.Task.Lifecycle() != task.Running || snapshot.Task.CancelRequested() || snapshot.Task.Admission().Binding != a || snapshot.Task.Admission().State != state || (intent.ExactDispatchID != "" && snapshot.Task.DispatchID() != intent.ExactDispatchID) {
			return domain.ErrState
		}
	}
	if err = selected.authority.Recheck(ctx, intent.Binding); err != nil {
		return err
	}
	if intent.Action != task.Cancel {
		err = selected.route.WithCurrent(ctx, func(current *task.CurrentBinding) error {
			if current == nil || *current != scope {
				return domain.ErrState
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	// Complete Task-owner waiting before the final read of the caller.
	// No journal/host work or lifetime gate acquisition follows that read.
	if err = selected.authority.caller(ctx); err != nil {
		return err
	}
	if err = c.available(ctx); err != nil {
		return err
	}
	// The caller read may have waited, so the route is asked again, from memory,
	// with nothing left to wait for before the write. The pending intention is
	// already durable: a refusal here leaves the outcome unknown.
	if err = selected.route.Sendable(intent.Action); err != nil {
		return err
	}
	if sent != nil {
		sent.Store(true)
	}
	return nil
}

// dispatches says which actions the record's client may write: only those of the
// operation the handoff is running over it. The caller holds the gate.
func (o *owned) dispatches(intent task.Intent, selected *bound, scope task.CurrentBinding) bool {
	if selected != o.served.active || selected.scope != scope || o.served.operation != intent.OperationID {
		return false
	}
	switch intent.Action {
	case task.Create, task.Continue, task.Message, task.Cancel:
		return true
	}
	return false
}
