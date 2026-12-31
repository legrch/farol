package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// CreateCommand carries the caller's own OperationID: a repeat with the same one
// is the same request.
type CreateCommand struct {
	OperationID, ProjectID, ExpectedRevision, Message string
	// DeadlineMillis is until when its caller waits, in Unix milliseconds. The run
	// bounds the whole call by it.
	DeadlineMillis string
}

// CreateResult names a dispatch only when Codex answered with its turn.
type CreateResult struct {
	TaskID, DispatchID string
	Accepted           bool
	Receipt            task.Receipt
}

// Create starts one worker per OperationID, however often and from however many
// calls or engine runs it is asked. An error other than task.ErrUnknown or
// capability.ErrHandoffHeld says that this call stored nothing.
func (call oneCall) Create(ctx context.Context, c CreateCommand) (*CreateResult, error) {
	s := call.s
	taskID, receipt, err := s.d.Effects.Create(ctx, call.by, capability.HandoffCreation{OperationID: c.OperationID, ProjectID: c.ProjectID, Revision: c.ExpectedRevision, Message: c.Message})
	if err != nil {
		return nil, err
	}
	out := &CreateResult{TaskID: taskID, Accepted: true, Receipt: receipt}
	if receipt.State == task.Known {
		out.DispatchID = c.OperationID
	}
	return out, nil
}

func (c *Connector) Create(ctx context.Context, d CreateCommand) (*CreateResult, error) {
	return changed(ctx, c, d.DeadlineMillis, task.Create, func(ctx context.Context, calls calls) (*CreateResult, error) {
		return calls.Create(ctx, d)
	})
}
