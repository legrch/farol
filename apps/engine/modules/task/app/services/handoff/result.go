package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type ResultQuery struct {
	TaskID, DispatchID string
}

// ResultResult is of one dispatch, also after a later one. Text is final only
// when Retained, which a completed turn whose text could not be read is not.
// Observed is that of StatusResult.
type ResultResult struct {
	TaskID, DispatchID string
	Lifecycle          task.Lifecycle
	Retained, Observed bool
	Text               string
}

func (call oneCall) Result(ctx context.Context, q ResultQuery) (*ResultResult, error) {
	s := call.s
	found, reader, err := s.told(ctx, call.caller, q.TaskID)
	if err != nil {
		return nil, err
	}
	// A result offers nothing, so an ended row asks no Codex.
	looking, end := s.looking(ctx)
	defer end()
	var observing *capability.HandoffGrant
	if unsettled(found) {
		observing = s.witnessing(looking, found.Task.Binding)
	}
	_, _, observed, err := s.observe(ctx, looking, observing, found)
	if err != nil {
		return nil, err
	}
	op, err := s.operation(ctx, reader, q.DispatchID)
	if err != nil {
		return nil, err
	}
	if op.Intent.TaskID != q.TaskID || op.Intent.Action != task.Create && op.Intent.Action != task.Continue {
		return nil, task.ErrNotFound
	}
	if !op.Settled {
		return nil, task.ErrUnknown
	}
	out := &ResultResult{TaskID: q.TaskID, DispatchID: q.DispatchID}
	if op.Receipt.State == task.Rejected {
		out.Lifecycle, out.Observed = task.Refused, true
	} else {
		run, err := op.Intent.Launch(op.Receipt)
		if err != nil {
			return nil, task.ErrUnknown
		}
		out.Lifecycle, out.Text = run.Lifecycle, run.Result
		out.Observed = observed || run.Lifecycle.Terminal()
		// Codex always ends a completed turn with text. Empty means unreadable.
		out.Retained = run.Lifecycle.Terminal() && (run.Lifecycle != task.Completed || run.Result != "")
	}
	if err := s.discloseJournal(ctx, call.caller, reader); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Connector) Result(ctx context.Context, q ResultQuery) (*ResultResult, error) {
	return seen(ctx, c, func(ctx context.Context, calls calls) (*ResultResult, error) {
		return calls.Result(ctx, q)
	})
}
