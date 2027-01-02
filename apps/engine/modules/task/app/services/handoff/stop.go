package handoff

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// StopHandoffCommand names the turn to stop in DispatchID.
type StopHandoffCommand struct {
	OperationID string
	TaskID      string
	DispatchID  string
	// DeadlineMillis is until when its caller waits, in Unix milliseconds. The run
	// bounds the whole call by it.
	DeadlineMillis string
}

// StopHandoffResult is three facts. Requested: the stop is in the journal, and ends the
// control of the turn for good. The receipt is known: Codex took it. Ended: the
// turn was seen to have ended, which a turn may also do by itself.
type StopHandoffResult struct {
	TaskID    string
	Requested bool
	Ended     bool
	Receipt   task.Receipt
}

// StopHandoff asks Codex once to interrupt the named turn, then looks whether it ended.
//
// Stop ends work, so it may still be sent while the run retires.
func (s *Service) StopHandoff(ctx context.Context, cmd StopHandoffCommand) (*StopHandoffResult, error) {
	return changed(ctx, s, cmd.DeadlineMillis, task.Cancel, func(ctx context.Context, one call) (*StopHandoffResult, error) {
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
		return &StopHandoffResult{
			TaskID:    cmd.TaskID,
			Requested: true,
			Ended:     stopped.Ended,
			Receipt:   stopped.Receipt,
		}, nil
	})
}
