package task

import (
	"context"

	"github.com/legrch/farol/modules/task/domain/task"
)

type DeliverCommand struct{ OperationID, TaskID string }
type DeliverResult struct {
	OperationID, TaskID string
	Receipt             task.Receipt
}

type DeliverExactCommand struct {
	OperationID, TaskID, ExpectedDispatchID string
	ExpectedReference                       task.Reference
}

// DeliverExactResult is the receipt of one admitted DeliverExact operation.
type DeliverExactResult struct {
	OperationID, TaskID string
	Receipt             task.Receipt
}

// DeliverExact admits the same terminal snapshot checked against both target
// identities. It never substitutes a newer dispatch after a separate read.
func (s *Service) DeliverExact(ctx context.Context, req DeliverExactCommand) (*DeliverExactResult, error) {
	if !exactTargetValid(req.ExpectedDispatchID, req.ExpectedReference) {
		return nil, task.ErrInvalid
	}
	out, err := s.deliver(ctx, DeliverCommand{req.OperationID, req.TaskID}, req.ExpectedDispatchID, &req.ExpectedReference)
	if err != nil {
		return nil, err
	}
	return (*DeliverExactResult)(out), nil
}

func (s *Service) Deliver(ctx context.Context, req DeliverCommand) (*DeliverResult, error) {
	return s.deliver(ctx, req, "", nil)
}
func (s *Service) deliver(ctx context.Context, req DeliverCommand, expectedDispatchID string, expectedReference *task.Reference) (*DeliverResult, error) {
	if !task.ID(req.OperationID) || !task.ID(req.TaskID) {
		return nil, task.ErrInvalid
	}
	// Delivery's message fingerprint is derived only from the retained result.
	if op, err := s.journal.Lookup(ctx, req.OperationID); err != nil {
		return nil, task.ErrUnknown
	} else if op != nil {
		if op.Intent.Action != task.Deliver || op.Intent.TaskID != req.TaskID || !exactTargetMatches(op.Intent, expectedDispatchID, expectedReference) {
			return nil, task.ErrConflict
		}
		if err := s.recheck(ctx, op.Intent.Binding); err != nil {
			return nil, err
		}
		if err := s.authority.RecheckParent(ctx, op.Intent.Parent); err != nil {
			return nil, err
		}
		r := op.Receipt
		if !op.Settled {
			r = task.Receipt{State: task.Uncertain}
		}
		return &DeliverResult{req.OperationID, req.TaskID, r}, nil
	}
	before, err := s.journal.Read(ctx, req.TaskID)
	if err != nil {
		return nil, classifiedRead(err)
	}
	if before == nil {
		return nil, task.ErrNotFound
	}
	if expectedReference != nil && (before.Task.DispatchID != expectedDispatchID || before.Task.Reference != *expectedReference) {
		return nil, task.ErrIdentity
	}
	current := before.Task
	if before.Pending != "" {
		return nil, task.ErrUnknown
	}
	if !current.Lifecycle.Terminal() || !current.Reference.Complete(current.Binding.Provider) || current.Parent.ThreadID == "" {
		return nil, task.ErrState
	}
	if err := s.authority.RecheckParent(ctx, current.Parent); err != nil {
		return nil, err
	}
	if current.DeliveryDispatchID == current.DispatchID {
		return nil, task.ErrState
	}
	if s.delivery == nil {
		return nil, task.ErrUnavailable
	}
	if err := s.recheck(ctx, current.Binding); err != nil {
		return nil, err
	}
	intent := task.Intent{OperationID: req.OperationID, TaskID: req.TaskID, Action: task.Deliver, Binding: current.Binding, Parent: current.Parent, Expected: current.Reference}
	if expectedReference != nil {
		intent.ExactDispatchID = expectedDispatchID
	}
	current, err = s.prepareAdmission(current, &intent)
	if err != nil {
		return nil, err
	}
	intent.Digest = s.fingerprint(intent, current.Result, "")
	admitted, err := s.journal.Admit(ctx, intent, before.Revision, current)
	if err != nil {
		return nil, s.admissionFailure(ctx, intent, err)
	}
	unknown := &DeliverResult{req.OperationID, req.TaskID, task.Receipt{State: task.Uncertain}}
	if !admitted.Claimed {
		if admitted.Operation.Intent != intent {
			return nil, task.ErrConflict
		}
		// A competing caller may finish the same operation while Admit waits.
		// Its retained receipt is evidence, not authority for this disclosure.
		receipt := unknown.Receipt
		if admitted.Operation.Settled {
			receipt = admitted.Operation.Receipt
		}
		err := s.recheck(ctx, current.Binding)
		if err == nil {
			err = s.authority.RecheckParent(ctx, current.Parent)
		}
		if err != nil {
			return withheld(unknown, receipt, err)
		}
		return &DeliverResult{req.OperationID, req.TaskID, receipt}, nil
	}
	held := s.recheck(ctx, current.Binding) == nil && s.authority.RecheckParent(ctx, current.Parent) == nil
	// Both checks may wait and nothing has been sent yet. A caller that left
	// meanwhile is refused. The intention is already durable, so a withdrawn
	// authority, or a route that can no longer keep the outcome, leaves it unknown.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !held || s.sendable(intent.Action) != nil {
		return unknown, nil
	}
	receipt, err := s.delivery.Send(ctx, current.Parent, req.OperationID, current.Reference, current.Result)
	if err != nil || (receipt.State != task.Known && receipt.State != task.Rejected) {
		return unknown, nil
	}
	if receipt.State == task.Known && receipt.Reference != current.Reference {
		return unknown, nil
	}
	if receipt.State == task.Rejected && !task.ID(receipt.Code) {
		return unknown, nil
	}
	current.DeliveryDispatchID = current.DispatchID
	if s.journal.Finish(ctx, req.OperationID, receipt, current) != nil {
		return unknown, nil
	}
	err = s.recheck(ctx, current.Binding)
	if err == nil {
		err = s.authority.RecheckParent(ctx, current.Parent)
	}
	if err != nil {
		return withheld(unknown, receipt, err)
	}
	return &DeliverResult{req.OperationID, req.TaskID, receipt}, nil
}
