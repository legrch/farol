package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type OperationQuery struct {
	OperationID string
}

// OperationResult is always Accepted: an operation that is not in the journal
// answers task.ErrNotFound.
type OperationResult struct {
	OperationID, TaskID string
	Action              task.Action
	Accepted            bool
	Receipt             task.Receipt
}

// Operation is how a caller learns what became of an answer it never got. It asks
// no provider. Collection or a foreground observation may settle the outcome.
func (call oneCall) Operation(ctx context.Context, q OperationQuery) (*OperationResult, error) {
	s := call.s
	grant, err := s.enter(ctx, call.caller)
	if err != nil {
		return nil, err
	}
	op, err := s.operation(ctx, grant, q.OperationID)
	if err != nil {
		return nil, err
	}
	// Result is the only connector operation that can disclose retained text.
	receipt := op.Receipt
	receipt.Result = ""
	out := &OperationResult{OperationID: op.Intent.OperationID, TaskID: op.Intent.TaskID, Action: op.Intent.Action, Accepted: true, Receipt: receipt}
	if err := s.discloseJournal(ctx, call.caller, grant); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Connector) Operation(ctx context.Context, q OperationQuery) (*OperationResult, error) {
	return seen(ctx, c, func(ctx context.Context, calls calls) (*OperationResult, error) {
		return calls.Operation(ctx, q)
	})
}
