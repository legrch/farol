package handoff

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// ReadHandoffResultCommand asks for the text of one dispatch. What it sees of a running turn
// it also stores.
type ReadHandoffResultCommand struct {
	TaskID     string
	DispatchID string
}

// ReadHandoffResultResult is of one dispatch, also after a later one. Text is final only
// when Retained, which a completed turn whose text could not be read is not.
// Observed is that of StatusResult.
type ReadHandoffResultResult struct {
	TaskID     string
	DispatchID string
	Lifecycle  task.Lifecycle
	Retained   bool
	Observed   bool
	Text       string
}

func (s *Service) ReadHandoffResult(ctx context.Context, cmd ReadHandoffResultCommand) (*ReadHandoffResultResult, error) {
	return seen(ctx, s, func(ctx context.Context, one call) (*ReadHandoffResultResult, error) {
		found, reader, err := one.told(ctx, cmd.TaskID)
		if err != nil {
			return nil, err
		}
		out, err := s.answered(ctx, one, reader, found, cmd)
		if err := one.closing(ctx, reader, err); err != nil {
			return nil, err
		}
		return out, nil
	})
}

// answered is the answer of the dispatch of a row that may be told under reader.
func (s *Service) answered(ctx context.Context, one call, reader *capabilityport.HandoffGrant, found *repoport.Snapshot, cmd ReadHandoffResultCommand) (*ReadHandoffResultResult, error) {
	// An ended row asks no Codex.
	looking, end := s.looking(ctx)
	defer end()
	var observing *capabilityport.HandoffGrant
	if found.Task.Unsettled(found.Pending) {
		observing = s.witnessing(looking, one, found.Task.Binding())
	}
	_, _, observed, err := one.observe(ctx, looking, observing, found)
	if err != nil {
		return nil, err
	}
	op, err := one.Observation.Operation(ctx, capabilityport.OperationParams{
		Grant:       reader,
		OperationID: cmd.DispatchID,
	})
	if err != nil {
		return nil, err
	}
	if op.Intent.TaskID != cmd.TaskID || op.Intent.Action != task.Create && op.Intent.Action != task.Continue {
		return nil, task.Absent(one.Journal.Fenced())
	}
	if !op.Settled {
		return nil, domain.ErrUnknown
	}
	out := &ReadHandoffResultResult{
		TaskID:     cmd.TaskID,
		DispatchID: cmd.DispatchID,
	}
	if op.Receipt.State == task.Rejected {
		out.Lifecycle, out.Observed = task.Refused, true
	} else {
		run, err := op.Intent.Launch(op.Receipt)
		if err != nil {
			return nil, domain.ErrUnknown
		}
		out.Lifecycle, out.Text = run.Lifecycle, run.Result
		out.Observed = observed || run.Lifecycle.Terminal()
		// Codex always ends a completed turn with text. Empty means unreadable.
		out.Retained = run.Lifecycle.Terminal() && (run.Lifecycle != task.Completed || run.Result != "")
	}
	return out, nil
}
