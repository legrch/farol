package observation

import (
	"context"
	"errors"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// settle stores progress and the verdict under the lifetime's turnstile.
// A read can reconnect. A failed journal write must never be repeated.
func (c *Capability) settle(ctx context.Context, grant *capabilityport.HandoffGrant, before *repoport.Snapshot) (*repoport.Snapshot, bool, error) {
	op, err := c.Operation(ctx, capabilityport.OperationParams{
		Grant:       grant,
		OperationID: before.Pending,
	})
	if err != nil {
		return nil, false, err
	}
	if op.Intent.Action == task.Create && op.Lineage == (task.Reference{}) {
		if err := c.Reject(ctx, *before); err != nil {
			return nil, false, err
		}
		now, err := c.Find(ctx, capabilityport.FindParams{
			Grant:  grant,
			TaskID: before.Task.ID(),
		})
		return now, false, err
	}
	var storeErr error
	var running bool
	err = c.d.Lifetime.Read(ctx, capabilityport.HandoffScope{
		Grant: grant,
		Turn:  op.Intent.Admission.Current(),
	}, func(ctx context.Context, turn capabilityport.HandoffTurn, route capabilityport.SelectedJournal) error {
		record := func(at task.Reference) error {
			storeErr = route.RecordProgress(context.WithoutCancel(ctx), repoport.RecordProgressParams{
				OperationID: op.Intent.OperationID,
				Lineage:     at,
			})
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
		storeErr = route.FinishTask(context.WithoutCancel(ctx), repoport.FinishTaskParams{
			OperationID: op.Intent.OperationID,
			Receipt:     receipt,
			Task:        next,
		})
		return nil
	})
	if storeErr != nil {
		return nil, false, storeErr
	}
	if err != nil {
		return nil, false, err
	}
	now, err := c.Find(ctx, capabilityport.FindParams{
		Grant:  grant,
		TaskID: before.Task.ID(),
	})
	return now, running, err
}

// learn reads what became of a lost answer. Running says that a message or a stop
// stays unknown because its turn was just seen to run.
func learn(ctx context.Context, turn capabilityport.HandoffTurn, binding task.Binding, op *repoport.OperationRecord, record func(task.Reference) error) (receipt task.Receipt, running bool, err error) {
	unknown := task.Receipt{State: task.Uncertain}
	i, at := op.Intent, op.Lineage
	if i.Action == task.Message || i.Action == task.Cancel {
		taken := task.Receipt{
			State:           task.Known,
			Reference:       i.Expected,
			Lifecycle:       task.Running,
			CancelRequested: i.Action == task.Cancel,
		}
		if at == i.Expected {
			return taken, false, nil // Recorded only once Codex had taken it.
		}
		// The text of the turn is not wanted, and a turn too large to tell it
		// must still be searched.
		lifecycle, err := turn.Lifecycle(ctx, clientport.LifecycleParams{
			Binding: binding,
			Turn:    i.Expected,
		})
		if err == nil && lifecycle != task.Running && !lifecycle.Terminal() {
			err = domain.ErrIdentity
		}
		if err != nil {
			return unknown, false, err
		}
		// Read after the look, an ended turn holds all it will ever hold.
		var unread error
		if i.Action == task.Message {
			message, err := turn.FindSteering(ctx, clientport.FindSteeringParams{
				Binding:   binding,
				Turn:      i.Expected,
				MessageID: i.OperationID,
			})
			if message != nil && err == nil {
				return taken, false, nil
			}
			if err != nil && !errors.Is(err, domain.ErrUnsupported) {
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
		return task.Receipt{
			State: task.Rejected,
			Code:  task.NeverKnown,
		}, false, nil
	}
	if !at.Complete(task.Codex) {
		if i.Action == task.Continue {
			at = i.Expected
		}
		// An operation is sent once, so its ID names one message for good.
		started, err := turn.FindNewTurn(ctx, clientport.FindNewTurnParams{
			Binding:   binding,
			Known:     at,
			MessageID: i.OperationID,
		})
		if err != nil || started == nil {
			return unknown, false, err
		}
		at.TurnID = *started
		if !at.Complete(task.Codex) {
			return unknown, false, domain.ErrIdentity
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
	return task.Receipt{
		State:     task.Known,
		Reference: at,
		Lifecycle: seen.Lifecycle,
		Result:    seen.Result,
	}, false, nil
}
