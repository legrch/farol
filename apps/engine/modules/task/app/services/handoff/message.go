package handoff

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// MessageCommand names the turn the caller saw in DispatchID.
type MessageCommand struct {
	OperationID string
	TaskID      string
	DispatchID  string
	Message     string
	// DeadlineMillis is until when its caller waits, in Unix milliseconds. The run
	// bounds the whole call by it.
	DeadlineMillis string
}

// MessageResult has the steered turn in DispatchID.
type MessageResult struct {
	TaskID     string
	DispatchID string
	Accepted   bool
	Receipt    task.Receipt
}

// Message steers the running turn. Codex took it when the receipt is known, which
// does not say that the turn acts on it.
func (s *Service) Message(ctx context.Context, cmd MessageCommand) (*MessageResult, error) {
	return changed(ctx, s, cmd.DeadlineMillis, task.Message, func(ctx context.Context, one call) (*MessageResult, error) {
		receipt, err := one.Effects.Follow(ctx, capabilityport.FollowParams{
			Party: one.by,
			Effect: capabilityport.HandoffEffect{
				Action:      task.Message,
				OperationID: cmd.OperationID,
				TaskID:      cmd.TaskID,
				DispatchID:  cmd.DispatchID,
				Message:     cmd.Message,
			},
		})
		if err != nil {
			return nil, err
		}
		return &MessageResult{
			TaskID:     cmd.TaskID,
			DispatchID: cmd.DispatchID,
			Accepted:   true,
			Receipt:    receipt,
		}, nil
	})
}
