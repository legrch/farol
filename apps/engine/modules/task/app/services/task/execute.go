package task

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (s *Service) executeWithDispatch(ctx context.Context, req mutationCommand, intent task.Intent, before repo.Snapshot, expectedDispatchID string) (*mutationResult, error) {
	// Resolve/Supports may await external work. Recheck the authority and the
	// original parent again before publishing any new launch/control intention.
	if err := s.admissible(ctx, intent.Action, intent.Binding, intent.Parent); err != nil {
		return nil, err
	}
	turn, err := before.Task.Prepare(intent, s.selected)
	if err != nil {
		return nil, err
	}
	prepared, intent := turn.Prepared()
	intent.Digest = s.fingerprint(intent, req.Message, expectedDispatchID)
	admitted, err := s.admit(ctx, intent, before, prepared)
	if err != nil {
		return nil, s.admissionFailure(ctx, intent, err)
	}
	if !admitted.Claimed { // Race with the same operation: compare the entire intent.
		if admitted.Operation.Intent != intent {
			return nil, task.ErrConflict
		}
		receipt := admitted.Operation.Receipt
		if !admitted.Operation.Settled {
			receipt = task.Receipt{State: task.Uncertain}
		}
		err := s.permitted(ctx, intent.Action, intent.Binding, intent.Parent)
		if err == nil {
			err = s.recheckParent(ctx, intent.Parent)
		}
		if err != nil {
			return withheld(response(intent, task.Receipt{State: task.Uncertain}), receipt, err)
		}
		return response(intent, receipt), nil
	}
	unknown := response(intent, task.Receipt{State: task.Uncertain})
	// Recheck after durable admission and directly before the one effect call.
	if err := s.permitted(ctx, intent.Action, intent.Binding, intent.Parent); err != nil {
		receipt := task.Receipt{State: task.Rejected, Code: "TASK_AUTHORITY_REFUSED"}
		next, err := turn.Apply(receipt)
		if err != nil {
			return unknown, nil
		}
		if s.journal.Finish(ctx, intent.OperationID, receipt, next) != nil {
			return unknown, nil
		}
		return response(intent, receipt), nil
	}
	provider := s.providers[intent.Binding.Provider]
	var lineage task.Reference
	progress := s.progress(func(ctx context.Context, ref task.Reference) error {
		if !turn.Accepts(lineage, ref) {
			s.fence()
			return task.ErrIdentity
		}
		if err := s.journal.Progress(ctx, intent.OperationID, ref); err != nil {
			s.fence()
			return err
		}
		lineage = ref
		return nil
	})
	if progress == nil {
		s.fence()
		return unknown, nil
	}
	recordLineage := func(ref task.Reference) error { return progress.Record(ctx, ref) }
	// Durable admission and progress construction do not preserve parent
	// authority. Check immediately before the dispatch.
	// A withdrawal after publication retains the pending intent as unknown;
	// never settle it as rejection, issue another admission or call the provider.
	// A task without a parent has no such caller, and is told that nothing was sent.
	// That read may also have waited while the journal broke or admission was
	// withdrawn, so the owned route is asked last.
	if s.recheckParent(ctx, intent.Parent) != nil || s.sendable(intent.Action) != nil {
		_ = progress.Close(func() error { return nil })
		if intent.Parent == (task.Parent{}) {
			return s.unsent(ctx, intent, turn), nil
		}
		return unknown, nil
	}
	receipt, dispatchErr := provider.DispatchObserved(ctx, client.Dispatch{Intent: intent, Message: req.Message}, recordLineage, s.recordExecution)
	// Join in-flight callbacks and seal the operation before reading lineage.
	// A callback failure remains binding even if the provider ignores it.
	progressErr := progress.Close(func() error {
		return turn.CheckReceipt(lineage, receipt)
	})
	if dispatchErr != nil || receipt.State == task.Uncertain || progressErr != nil {
		s.fence()
		return unknown, nil
	}
	next, err := turn.Apply(receipt)
	if err != nil {
		s.fence()
		return unknown, nil
	}

	if s.journal.Finish(ctx, intent.OperationID, receipt, next) != nil {
		return unknown, nil
	}
	// Retain the actual durable provider receipt even when the original parent
	// withdrew during dispatch/Finish. Withhold this mutation disclosure; retained
	// query APIs remain separate and do not dispatch or deliver to that parent.
	err = s.permitted(ctx, intent.Action, intent.Binding, intent.Parent)
	if err == nil {
		err = s.recheckParent(ctx, intent.Parent)
	}
	if err != nil {
		return withheld(unknown, receipt, err)
	}
	return response(intent, receipt), nil
}

// admit stores the intent. An operation is pending here only when a stop takes its
// place.
func (s *Service) admit(ctx context.Context, intent task.Intent, before repo.Snapshot, prepared task.Task) (*repo.Admission, error) {
	if before.Pending == "" {
		return s.journal.Admit(ctx, intent, before.Revision, prepared)
	}
	return s.journal.AdmitStop(ctx, intent, before.Revision, prepared, before.Pending)
}

// A CAS conflict alone is uncertainty. For an exact mutation, only a retained
// different intent proves an operation-key conflict; no receipt is disclosed,
// no absent read authorizes retry, and legacy error behavior stays unchanged.
func (s *Service) admissionFailure(ctx context.Context, intent task.Intent, err error) error {
	if errors.Is(err, task.ErrBusy) {
		return task.ErrBusy // Refused inside the update, so nothing was stored.
	}
	if errors.Is(err, task.ErrFull) {
		// Refused before the write too. Any other ErrUnavailable of the journal
		// does not say that, and stays unknown.
		return task.ErrUnavailable
	}
	if intent.ExactDispatchID != "" && errors.Is(err, task.ErrConflict) {
		if original, lookupErr := s.journal.Lookup(ctx, intent.OperationID); lookupErr == nil && original != nil && original.Intent != intent {
			return task.ErrConflict
		}
	}
	return task.ErrUnknown
}

// unsent settles a stored effect that never reached its provider, so that it does
// not hold the task and its folder. The caller may be gone by then. What the
// journal cannot store stays unknown.
func (s *Service) unsent(ctx context.Context, intent task.Intent, turn task.Operation) *mutationResult {
	receipt := task.Receipt{State: task.Rejected, Code: task.NotSent}
	next, err := turn.Apply(receipt)
	if err == nil {
		err = s.journal.Finish(context.WithoutCancel(ctx), intent.OperationID, receipt, next)
	}
	if err != nil {
		s.fence()
		return response(intent, task.Receipt{State: task.Uncertain})
	}
	return response(intent, receipt)
}

// recordExecution is the selected provider's sink for what it observed of a
// dispatch, not a public caller tool. No event can settle a mutation or replace
// deterministic terminal evidence.
func (s *Service) recordExecution(ctx context.Context, e task.ExecutionEvent) error {
	if !task.ID(e.RunID) || !task.ID(e.DispatchID) || s.owned != nil && e.RunID != s.selected.TaskID {
		return task.ErrInvalid
	}
	op, err := s.journal.Lookup(ctx, e.DispatchID)
	if err != nil {
		return task.ErrUnknown
	}
	if op == nil {
		return task.ErrNotFound
	}
	if op.Intent.TaskID != e.RunID || !e.Valid(op.Intent.Binding.Provider) || e.Sequence != 0 || op.Intent.Action != task.Create && op.Intent.Action != task.Continue && op.Intent.Action != task.Resume {
		return task.ErrIdentity
	}
	ref := op.Lineage
	if op.Settled && op.Receipt.State == task.Known {
		ref = op.Receipt.Reference
	}
	if ref != e.Reference {
		return task.ErrIdentity
	}
	if op.Settled && op.Receipt.State != task.Known {
		return task.ErrState
	}
	if err := s.recheck(ctx, op.Intent.Binding); err != nil {
		return err
	}
	if op.Settled && op.Receipt.Lifecycle.Terminal() {
		return nil // Ignore exact late metadata AFTER authority recheck.
	}
	if err := s.journal.RecordEvent(ctx, e); err != nil {
		s.fence()
		return err
	}
	return s.recheck(ctx, op.Intent.Binding)
}
