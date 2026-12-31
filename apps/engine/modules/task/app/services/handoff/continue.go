package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// ContinueCommand names the ended turn that the next one follows.
type ContinueCommand MessageCommand

// ContinueResult names the new dispatch only when Codex answered with its turn.
type ContinueResult MessageResult

// Continue starts the next turn of a task whose last one completed, failed or was
// interrupted, also one that was stopped.
func (s *Service) Continue(ctx context.Context, c ContinueCommand) (*ContinueResult, error) {
	return changed(ctx, s, c.DeadlineMillis, task.Continue, func(ctx context.Context, one call) (*ContinueResult, error) {
		receipt, err := one.Effects.Follow(ctx, one.by, capability.HandoffEffect{Action: task.Continue, OperationID: c.OperationID, TaskID: c.TaskID, DispatchID: c.DispatchID, Message: c.Message})
		if err != nil {
			return nil, err
		}
		out := &ContinueResult{TaskID: c.TaskID, Accepted: true, Receipt: receipt}
		if receipt.State == task.Known {
			out.DispatchID = c.OperationID
		}
		return out, nil
	})
}
