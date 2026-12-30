package handoff

import (
	"context"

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

func (call Call) Result(ctx context.Context, q ResultQuery) (*ResultResult, error) {
	s := call.s
	grant, err := s.enter(ctx, call.caller)
	if err != nil {
		return nil, err
	}
	_, observed, err := s.latest(ctx, grant, q.TaskID)
	if err != nil {
		return nil, err
	}
	op, err := s.operation(ctx, grant, q.DispatchID)
	if err != nil {
		return nil, err
	}
	if op.Intent.TaskID != q.TaskID || op.Intent.Action != task.Create && op.Intent.Action != task.Continue {
		return nil, task.ErrNotFound
	}
	if !op.Settled {
		return nil, task.ErrUnknown
	}
	out := &ResultResult{TaskID: q.TaskID, DispatchID: q.DispatchID, Lifecycle: op.Receipt.Lifecycle, Retained: op.Receipt.Lifecycle.Terminal(), Observed: observed || op.Receipt.Lifecycle.Terminal(), Text: op.Receipt.Result}
	// Codex always ends a completed turn with a text: none here was not read.
	if op.Receipt.Lifecycle == task.Completed && op.Receipt.Result == "" {
		out.Retained = false
	}
	if op.Receipt.State == task.Rejected {
		out.Lifecycle, out.Observed = task.Refused, true
	}
	if err := s.disclose(ctx, call.caller, grant); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Connector) Result(ctx context.Context, q ResultQuery) (*ResultResult, error) {
	return seen(ctx, c, func(ctx context.Context, calls calls) (*ResultResult, error) {
		return calls.Result(ctx, q)
	})
}
