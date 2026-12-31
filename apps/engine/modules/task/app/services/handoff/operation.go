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
	if err := asked(ctx, call.by.Caller); err != nil {
		return nil, err
	}
	if !task.ID(q.OperationID) {
		return nil, task.ErrInvalid
	}
	op, err := s.d.Journal.Lookup(ctx, q.OperationID)
	if err != nil {
		return nil, task.ErrUnknown
	}
	if op == nil || !s.own(op.Intent.Binding, op.Intent.Parent, op.Intent.Admission) {
		return nil, task.Absent(s.d.Journal.Fenced())
	}
	reader, err := s.d.Access.Reading(ctx, call.by, op.Intent.Binding)
	if err != nil {
		return nil, s.concealed(err)
	}
	// Result is the only connector operation that can disclose retained text.
	receipt := op.Receipt
	receipt.Result = ""
	out := &OperationResult{OperationID: op.Intent.OperationID, TaskID: op.Intent.TaskID, Action: op.Intent.Action, Accepted: true, Receipt: receipt}
	if err := s.closing(ctx, call.by, reader, nil); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Connector) Operation(ctx context.Context, q OperationQuery) (*OperationResult, error) {
	return seen(ctx, c, func(ctx context.Context, calls calls) (*OperationResult, error) {
		return calls.Operation(ctx, q)
	})
}
