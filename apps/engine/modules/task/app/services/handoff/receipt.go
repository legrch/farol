package handoff

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// No turn can be requested before its thread is durable. Claim the original
// operation before checking the journal again, without opening a provider.
func (s *Service) rejectUnstarted(ctx context.Context, before repo.Snapshot) error {
	if before.Task.Admission.Binding.OwnerID != s.d.Origin.OwnerID {
		return task.ErrNotFound
	}
	done, err := s.d.Lifetime.Claim(before.Pending, owner)
	if err != nil {
		return err
	}
	defer done()
	// A caller that has left begins no write, and a write that began is finished:
	// cut short, it would leave the journal unsure of it.
	if ctx.Err() != nil {
		return task.ErrUnavailable
	}
	return s.d.Journal.RejectUnstarted(context.WithoutCancel(ctx), before)
}

// settle stores progress and the verdict under the lifetime's turnstile.
// A read can reconnect. A failed journal write must never be repeated.
func (s *Service) settle(ctx context.Context, grant *capability.HandoffGrant, before *repo.Snapshot) (*repo.Snapshot, bool, error) {
	op, err := s.operation(ctx, grant, before.Pending)
	if err != nil {
		return nil, false, err
	}
	if op.Intent.Action == task.Create && op.Lineage == (task.Reference{}) {
		if err := s.rejectUnstarted(ctx, *before); err != nil {
			return nil, false, err
		}
		now, err := s.find(ctx, grant, before.Task.ID)
		return now, false, err
	}
	var storeErr error
	var running bool
	err = s.d.Lifetime.Read(ctx, capability.HandoffScope{Grant: grant, Turn: op.Intent.Admission.Current()}, func(ctx context.Context, turn capability.HandoffTurn, route repo.SelectedJournal) error {
		record := func(at task.Reference) error {
			storeErr = route.Progress(context.WithoutCancel(ctx), op.Intent.OperationID, at)
			if storeErr == nil {
				op.Lineage = at
			}
			return storeErr
		}
		receipt, seenRunning, err := learn(ctx, turn, grant.Selection.Binding(), op, record)
		if storeErr != nil {
			return nil
		}
		running = seenRunning
		if err != nil || receipt.State == task.Uncertain {
			return err
		}
		next, err := task.Pending(before.Task, op.Intent).Apply(receipt)
		if err != nil {
			return err
		}
		storeErr = route.Finish(context.WithoutCancel(ctx), op.Intent.OperationID, receipt, next)
		return nil
	})
	if storeErr != nil {
		return nil, false, storeErr
	}
	if err != nil {
		return nil, false, err
	}
	now, err := s.find(ctx, grant, before.Task.ID)
	return now, running, err
}

// learn reads what became of a lost answer. Running says that a message or a stop
// stays unknown because its turn was just seen to run.
func learn(ctx context.Context, turn capability.HandoffTurn, binding task.Binding, op *repo.Operation, record func(task.Reference) error) (receipt task.Receipt, running bool, err error) {
	unknown := task.Receipt{State: task.Uncertain}
	i, at := op.Intent, op.Lineage
	if i.Action == task.Message || i.Action == task.Cancel {
		taken := task.Receipt{State: task.Known, Reference: i.Expected, Lifecycle: task.Running, CancelRequested: i.Action == task.Cancel}
		if at == i.Expected {
			return taken, false, nil // Recorded only once Codex had taken it.
		}
		// The text of the turn is not wanted, and a turn too large to tell it
		// must still be searched.
		lifecycle, err := turn.Lifecycle(ctx, binding, i.Expected)
		if err == nil && lifecycle != task.Running && !lifecycle.Terminal() {
			err = task.ErrIdentity
		}
		if err != nil {
			return unknown, false, err
		}
		// Read after the look, an ended turn holds all it will ever hold.
		var unread error
		if i.Action == task.Message {
			found, err := turn.Steered(ctx, binding, i.Expected, i.OperationID)
			if found && err == nil {
				return taken, false, nil
			}
			if err != nil && !errors.Is(err, task.ErrUnsupported) {
				unread = err
			}
		}
		switch {
		case lifecycle == task.Running:
			return unknown, true, nil
		case unread != nil:
			return unknown, false, unread
		case i.Action == task.Cancel && lifecycle == task.Interrupted:
			return taken, false, nil
		}
		// Codex may have taken a stop too, and the turn have ended before it acted.
		return task.Receipt{State: task.Rejected, Code: task.NeverKnown}, false, nil
	}
	if !at.Complete(task.Codex) {
		if i.Action == task.Continue {
			at = i.Expected
		}
		// An operation is sent once, so its ID names one message for good.
		started, found, err := turn.NewTurn(ctx, binding, at, i.OperationID)
		if err != nil || !found {
			return unknown, false, err
		}
		at.TurnID = started
		if !at.Complete(task.Codex) {
			return unknown, false, task.ErrIdentity
		}
		// The start is proved even if the separate observation fails.
		if err := record(at); err != nil {
			return unknown, false, err
		}
	}
	seen, err := look(ctx, turn, binding, at)
	if err != nil {
		return unknown, false, err
	}
	return task.Receipt{State: task.Known, Reference: at, Lifecycle: seen.Lifecycle, Result: seen.Result}, false, nil
}
