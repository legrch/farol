package handoff

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type ReadOperationQuery struct {
	OperationID string
}

// ReadOperationResult is always Accepted: an operation that is not in the journal
// answers domain.ErrNotFound.
type ReadOperationResult struct {
	OperationID string
	TaskID      string
	Action      task.Action
	Accepted    bool
	Receipt     task.Receipt
}

// ReadOperation is how a caller learns what became of an answer it never got. It asks
// no provider. Collection or a foreground observation may settle the outcome.
func (s *Service) ReadOperation(ctx context.Context, q ReadOperationQuery) (*ReadOperationResult, error) {
	return seen(ctx, s, func(ctx context.Context, one call) (*ReadOperationResult, error) {
		if err := asked(ctx, one.by.Caller); err != nil {
			return nil, err
		}
		if !task.ID(q.OperationID) {
			return nil, domain.ErrInvalid
		}
		op, err := one.Journal.FindOperation(ctx, q.OperationID)
		if err != nil {
			return nil, domain.ErrUnknown
		}
		if op == nil || !one.own(op.Intent.Binding, op.Intent.Parent, op.Intent.Admission) {
			return nil, task.Absent(one.Journal.Fenced())
		}
		reader, err := one.Access.Reading(ctx, capabilityport.ReadingParams{
			Party:   one.by,
			Binding: op.Intent.Binding,
		})
		if err != nil {
			return nil, one.concealed(err)
		}
		// Result is the only connector operation that can disclose retained text.
		receipt := op.Receipt
		receipt.Result = ""
		out := &ReadOperationResult{
			OperationID: op.Intent.OperationID,
			TaskID:      op.Intent.TaskID,
			Action:      op.Intent.Action,
			Accepted:    true,
			Receipt:     receipt,
		}
		if err := one.closing(ctx, reader, nil); err != nil {
			return nil, err
		}
		return out, nil
	})
}
