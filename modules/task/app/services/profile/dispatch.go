package profile

import (
	"context"

	"github.com/legrch/farol/modules/task/app/port"
	"github.com/legrch/farol/modules/task/domain/task"
)

// recheckDispatch is the client's immutable hook at its physical write boundary.
// It checks the same durable pending operation, current Task route and actual
// parent after provider waits; reads grant no fresh admission.
func (s *Service) recheckDispatch(ctx context.Context, intent task.Intent) error {
	if err := s.available(ctx); err != nil {
		return err
	}
	a := intent.Admission
	scope := port.CurrentBinding{OwnerID: a.OwnerID, SessionID: a.SessionID, TaskID: a.TaskID, TaskEpoch: a.TaskEpoch, ParticipantID: a.ParticipantID, TurnID: a.TurnID}
	s.d.Gate.Lock()
	record := s.tasks[intent.TaskID]
	if record == nil || record.selection.Binding() != intent.Binding || record.parent != intent.Parent || !a.Valid() || a.TaskID != intent.TaskID || (intent.Action != task.Create && intent.Action != task.Continue && intent.Action != task.Message) {
		s.d.Gate.Unlock()
		return task.ErrIdentity
	}
	selected, ok := record.turns[scope]
	s.d.Gate.Unlock()
	if !ok {
		return task.ErrIdentity
	}
	operation, err := selected.route.Lookup(ctx, intent.OperationID)
	if err != nil {
		return err
	}
	if operation == nil || operation.Settled || operation.Intent != intent {
		return task.ErrUnknown
	}
	if intent.Action == task.Message {
		// Steer controls the existing running dispatch, never a newly selected
		// turn. A matching pending intent alone cannot refresh its active target.
		snapshot, readErr := selected.route.Read(ctx, intent.TaskID)
		if readErr != nil {
			return readErr
		}
		if snapshot == nil || snapshot.Pending != intent.OperationID || snapshot.Task.ID != intent.TaskID || snapshot.Task.Binding != intent.Binding || snapshot.Task.Parent != intent.Parent || snapshot.Task.Reference != intent.Expected || !intent.Expected.Complete(task.Codex) || snapshot.Task.Lifecycle != task.Running || snapshot.Task.CancelRequested || snapshot.Task.Admission.Binding != a || snapshot.Task.Admission.State != task.AdmissionActive {
			return task.ErrState
		}
	}
	if err = selected.authority.Recheck(ctx, intent.Binding); err != nil {
		return err
	}
	err = selected.route.WithCurrent(ctx, func(current *port.CurrentBinding) error {
		if current == nil || *current != scope {
			return task.ErrState
		}
		return nil
	})
	if err != nil {
		return err
	}
	// Complete Task-owner waiting before the final actual Chat parent read.
	// No journal/host work or lifetime gate acquisition follows that read.
	if err = selected.authority.RecheckParent(ctx, intent.Parent); err != nil {
		return err
	}
	if err = s.available(ctx); err != nil {
		return err
	}
	// The parent read may have waited, so the route is asked again, from memory,
	// with nothing left to wait for before the write. The pending intention is
	// already durable: a refusal here leaves the outcome unknown.
	return selected.route.Sendable(intent.Action)
}
