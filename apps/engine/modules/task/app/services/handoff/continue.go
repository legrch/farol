package handoff

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// ContinueCommand names the ended turn that the next one follows.
type ContinueCommand MessageCommand

// ContinueResult names the new dispatch only when Codex answered with its turn.
type ContinueResult MessageResult

// Continue starts the next turn of a task whose last one completed, failed or was
// interrupted, also one that was stopped.
func (s *Service) Continue(ctx context.Context, cmd ContinueCommand) (*ContinueResult, error) {
	return changed(ctx, s, cmd.DeadlineMillis, task.Continue, func(ctx context.Context, one call) (*ContinueResult, error) {
		receipt, err := one.Effects.Follow(ctx, capabilityport.FollowParams{
			Party: one.by,
			Effect: capabilityport.HandoffEffect{
				Action:      task.Continue,
				OperationID: cmd.OperationID,
				TaskID:      cmd.TaskID,
				DispatchID:  cmd.DispatchID,
				Message:     cmd.Message,
			},
		})
		if err != nil {
			return nil, err
		}
		out := &ContinueResult{
			TaskID:   cmd.TaskID,
			Accepted: true,
			Receipt:  receipt,
		}
		if receipt.State == task.Known {
			out.DispatchID = cmd.OperationID
		}
		return out, nil
	})
}
