package handoff

import (
	"context"

	"github.com/legrch/farol/modules/task/app/ports/capability"
	"github.com/legrch/farol/modules/task/app/ports/repo"
	"github.com/legrch/farol/modules/task/domain/task"
)

const (
	// notStarted is the code of a create that asked for no turn.
	notStarted = "TASK_TURN_NOT_STARTED"
	// endedFirst is the code of a stop whose turn ended by itself.
	endedFirst = "TASK_TURN_ENDED_FIRST"
)

// verdict says what became of a pending operation. An uncertain receipt leaves it
// pending.
type verdict func(context.Context, capability.HandoffTurn, *repo.Operation) (task.Receipt, error)

// settle stores the verdict on the pending operation of a task and reads the task
// again. Nothing is sent: the turn comes over the reading client. The caller
// holds the lifetime's turnstile.
func (s *Service) settle(ctx context.Context, grant *capability.HandoffGrant, before *repo.Snapshot, decide verdict) (*repo.Snapshot, error) {
	op, err := s.operation(ctx, grant, before.Pending)
	if err != nil {
		return nil, err
	}
	err = s.d.Lifetime.Read(ctx, scope(grant, op.Intent.Admission), func(ctx context.Context, turn capability.HandoffTurn, route repo.SelectedJournal) error {
		receipt, err := decide(ctx, turn, op)
		if err != nil || receipt.State == task.Uncertain {
			return err
		}
		return route.Finish(ctx, op.Intent.OperationID, receipt, after(before.Task, op.Intent, receipt))
	})
	if err != nil {
		return nil, err
	}
	return s.find(ctx, grant, before.Task.ID)
}

// never gives up on an unknown message or stop of a turn that is to be stopped.
func never(context.Context, capability.HandoffTurn, *repo.Operation) (task.Receipt, error) {
	return task.Receipt{State: task.Rejected, Code: task.NeverKnown}, nil
}

// learn reads what became of a lost answer. Running says that a message or a stop
// stays unknown because its turn was just seen to run. Dispatch is the one the task
// was at when the operation was sent.
func (s *Service) learn(ctx context.Context, turn capability.HandoffTurn, binding task.Binding, op *repo.Operation, dispatch string) (receipt task.Receipt, running bool, err error) {
	unknown := task.Receipt{State: task.Uncertain}
	i, at := op.Intent, op.Lineage
	if i.Action == task.Message || i.Action == task.Cancel {
		taken := task.Receipt{State: task.Known, Reference: i.Expected, Lifecycle: task.Running, CancelRequested: i.Action == task.Cancel}
		if at == i.Expected {
			return taken, false, nil // Recorded only once Codex had taken it.
		}
		seen, err := look(ctx, turn, binding, i.Expected)
		switch {
		case err != nil:
			return unknown, false, err
		case seen.Lifecycle == task.Running:
			return unknown, true, nil
		case i.Action == task.Message:
			return task.Receipt{State: task.Rejected, Code: task.NeverKnown}, false, nil
		case seen.Lifecycle == task.Interrupted:
			return taken, false, nil
		}
		return task.Receipt{State: task.Rejected, Code: endedFirst}, false, nil
	}
	if !at.Complete(task.Codex) {
		if i.Action == task.Continue {
			at = i.Expected
		} else if at.ThreadID == "" {
			// A turn is asked for only in a recorded thread.
			return task.Receipt{State: task.Rejected, Code: notStarted}, false, nil
		}
		// The journal has no message, only the digest that one and the rest of the
		// intent give.
		sent := i
		sent.Digest = ""
		started, found := turn.NewTurn(ctx, binding, at, func(message string) bool {
			return s.d.Fingerprint(sent, message, dispatch) == i.Digest
		})
		if !found {
			return unknown, false, nil
		}
		at.TurnID = started
	}
	seen, err := look(ctx, turn, binding, at)
	if err != nil {
		return unknown, false, err
	}
	return task.Receipt{State: task.Known, Reference: at, Lifecycle: seen.Lifecycle, Result: seen.Result}, false, nil
}

// after is the task once the operation is settled. The journal checks every step
// of it again.
func after(t task.Task, i task.Intent, r task.Receipt) task.Task {
	switch {
	case r.State == task.Rejected && i.Action == task.Create:
		t.Lifecycle = task.Refused
	case r.State == task.Rejected || i.Action == task.Message:
	case i.Action == task.Cancel:
		t.CancelRequested = true
	default:
		t.Reference, t.Lifecycle, t.Result = r.Reference, r.Lifecycle, r.Result
		t.DispatchID, t.DeliveryDispatchID, t.CancelRequested = i.OperationID, "", false
	}
	if t.Admission.State == task.AdmissionActive && (t.Lifecycle.Terminal() || t.Lifecycle == task.Refused) {
		t.Admission.State = task.AdmissionClosed
	}
	return t
}
