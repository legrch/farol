package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// MessageCommand names the turn the caller saw in DispatchID.
type MessageCommand struct {
	OperationID, TaskID, DispatchID, Message string
	// DeadlineMillis is until when its caller waits, in Unix milliseconds. The run
	// bounds the whole call by it.
	DeadlineMillis string
}

// MessageResult has the steered turn in DispatchID.
type MessageResult struct {
	TaskID, DispatchID string
	Accepted           bool
	Receipt            task.Receipt
}

// Message steers the running turn. Codex took it when the receipt is known, which
// does not say that the turn acts on it.
func (call oneCall) Message(ctx context.Context, c MessageCommand) (*MessageResult, error) {
	s := call.s
	receipt, err := s.change(ctx, call.caller, capability.HandoffEffect{Action: task.Message, OperationID: c.OperationID, TaskID: c.TaskID, DispatchID: c.DispatchID, Message: c.Message}, s.follow)
	if err != nil {
		return nil, err
	}
	return &MessageResult{TaskID: c.TaskID, DispatchID: c.DispatchID, Accepted: true, Receipt: receipt}, nil
}

func (c *Connector) Message(ctx context.Context, d MessageCommand) (*MessageResult, error) {
	return changed(ctx, c, d.DeadlineMillis, task.Message, func(ctx context.Context, calls calls) (*MessageResult, error) {
		return calls.Message(ctx, d)
	})
}
