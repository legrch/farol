package handoff

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// StopCommand names the turn to stop in DispatchID.
type StopCommand struct {
	OperationID string
	TaskID      string
	DispatchID  string
	// DeadlineMillis is until when its caller waits, in Unix milliseconds. The run
	// bounds the whole call by it.
	DeadlineMillis string
}

// StopResult is three facts. Requested: the stop is in the journal, and ends the
// control of the turn for good. The receipt is known: Codex took it. Ended: the
// turn was seen to have ended, which a turn may also do by itself.
type StopResult struct {
	TaskID    string
	Requested bool
	Ended     bool
	Receipt   task.Receipt
}

// Stop asks Codex once to interrupt the named turn, then looks whether it ended.
//
// Stop ends work, so it may still be sent while the run retires.
func (s *Service) Stop(ctx context.Context, cmd StopCommand) (*StopResult, error) {
	return changed(ctx, s, cmd.DeadlineMillis, task.Cancel, func(ctx context.Context, one call) (*StopResult, error) {
		stopped, err := one.Effects.Stop(ctx, capabilityport.StopParams{
			Party: one.by,
			Effect: capabilityport.HandoffEffect{
				Action:      task.Cancel,
				OperationID: cmd.OperationID,
				TaskID:      cmd.TaskID,
				DispatchID:  cmd.DispatchID,
			},
		})
		if err != nil {
			return nil, err
		}
		return &StopResult{
			TaskID:    cmd.TaskID,
			Requested: true,
			Ended:     stopped.Ended,
			Receipt:   stopped.Receipt,
		}, nil
	})
}
