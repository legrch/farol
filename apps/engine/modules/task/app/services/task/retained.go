package task

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (s *Service) replay(ctx context.Context, req mutationCommand, binding *task.Binding, parent *task.Parent) (*mutationResult, bool, error) {
	return s.replayWithDispatch(ctx, req, binding, parent, "")
}

func (s *Service) replayWithDispatch(ctx context.Context, req mutationCommand, binding *task.Binding, parent *task.Parent, expectedDispatchID string) (*mutationResult, bool, error) {
	return s.replayWithTarget(ctx, req, binding, parent, expectedDispatchID, nil)
}

func (s *Service) replayWithTarget(ctx context.Context, req mutationCommand, binding *task.Binding, parent *task.Parent, expectedDispatchID string, expectedReference *task.Reference) (*mutationResult, bool, error) {
	op, err := s.journal.Lookup(ctx, req.OperationID)
	if err != nil {
		return nil, true, task.ErrUnknown
	}
	if op == nil {
		return nil, false, nil
	}
	intent := op.Intent
	original := intent.Digest
	intent.Digest = ""
	if intent.TaskID != req.TaskID || intent.Action != req.Action || !exactTargetMatches(intent, expectedDispatchID, expectedReference) || s.fingerprint(intent, req.Message, expectedDispatchID) != original || (binding != nil && intent.Binding != *binding) || (parent != nil && intent.Parent != *parent) {
		return nil, true, task.ErrConflict
	}
	if err := s.recheck(ctx, op.Intent.Binding); err != nil {
		return nil, true, err
	}
	if err := s.recheckParent(ctx, op.Intent.Parent); err != nil {
		return nil, true, err
	}
	receipt := op.Receipt
	if !op.Settled {
		receipt = task.Receipt{State: task.Uncertain}
	}
	return response(op.Intent, receipt), true, nil
}
