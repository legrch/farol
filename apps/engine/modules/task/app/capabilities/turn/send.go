package turn

import (
	"context"
	"errors"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (t *turn) execute(ctx context.Context, message string, intent task.Intent, before repoport.Snapshot, expectedDispatchID string) (none task.Receipt, err error) {
	// Resolve/Supports may await external work. Recheck the authority again before
	// publishing any new launch/control intention.
	if err := t.permitted(ctx, intent.Action, intent.Binding); err != nil {
		return none, err
	}
	turn, err := before.Task.Prepare(intent, t.selected)
	if err != nil {
		return none, err
	}
	prepared, intent := turn.Prepared()
	intent.Digest = task.Fingerprint(intent, message, expectedDispatchID)
	admitted, err := t.admit(ctx, intent, before, prepared)
	if err != nil {
		return none, t.admissionFailure(ctx, intent, err)
	}
	if !admitted.Claimed { // Race with the same operation: compare the entire intent.
		if admitted.Operation.Intent != intent {
			return none, domain.ErrConflict
		}
		receipt := admitted.Operation.Receipt
		if !admitted.Operation.Settled {
			receipt = task.Receipt{State: task.Uncertain}
		}
		if err := t.permitted(ctx, intent.Action, intent.Binding); err != nil {
			return withheld(receipt, err)
		}
		return receipt, nil
	}
	unknown := task.Receipt{State: task.Uncertain}
	// Recheck after durable admission and directly before the one effect call.
	if err := t.permitted(ctx, intent.Action, intent.Binding); err != nil {
		receipt := task.Receipt{
			State: task.Rejected,
			Code:  "TASK_AUTHORITY_REFUSED",
		}
		next, err := turn.Apply(receipt)
		if err != nil {
			return unknown, nil
		}
		if t.route.FinishTask(ctx, repoport.FinishTaskParams{
			OperationID: intent.OperationID,
			Receipt:     receipt,
			Task:        next,
		}) != nil {
			return unknown, nil
		}
		return receipt, nil
	}
	var lineage task.Reference
	progress := t.progress.New(func(ctx context.Context, ref task.Reference) error {
		if !turn.Accepts(lineage, ref) {
			t.fence()
			return domain.ErrIdentity
		}
		if err := t.route.RecordProgress(ctx, repoport.RecordProgressParams{
			OperationID: intent.OperationID,
			Lineage:     ref,
		}); err != nil {
			t.fence()
			return err
		}
		lineage = ref
		return nil
	})
	if progress == nil {
		t.fence()
		return unknown, nil
	}
	recordLineage := func(ref task.Reference) error { return progress.Record(ctx, ref) }
	// Durable admission and progress construction may have waited while the
	// journal broke or admission was withdrawn, so the owned route is asked right
	// before the dispatch. Nothing was sent then, and the caller is told so.
	if t.sendable(intent.Action) != nil {
		_ = progress.Close(func() error { return nil })
		return t.unsent(ctx, intent, turn), nil
	}
	receipt, dispatchErr := t.provider.DispatchObserved(ctx, clientport.DispatchObservedParams{
		Dispatch: clientport.Dispatch{
			Intent:  intent,
			Message: message,
		},
		Progress: recordLineage,
		Record:   t.recordExecution,
	})
	// Join in-flight callbacks and seal the operation before reading lineage.
	// A callback failure remains binding even if the provider ignores it.
	progressErr := progress.Close(func() error {
		return turn.CheckReceipt(lineage, receipt)
	})
	if dispatchErr != nil || receipt.State == task.Uncertain || progressErr != nil {
		t.fence()
		return unknown, nil
	}
	next, err := turn.Apply(receipt)
	if err != nil {
		t.fence()
		return unknown, nil
	}

	if t.route.FinishTask(ctx, repoport.FinishTaskParams{
		OperationID: intent.OperationID,
		Receipt:     receipt,
		Task:        next,
	}) != nil {
		return unknown, nil
	}
	// Retain the actual durable provider receipt even when authority was
	// withdrawn during dispatch/Finish. Withhold this mutation disclosure;
	// retained query APIs remain separate and do not dispatch.
	if err := t.permitted(ctx, intent.Action, intent.Binding); err != nil {
		return withheld(receipt, err)
	}
	return receipt, nil
}

// admit stores the intent. An operation is pending here only when a stop takes its
// place.
func (t *turn) admit(ctx context.Context, intent task.Intent, before repoport.Snapshot, prepared task.Task) (*repoport.Admission, error) {
	if before.Pending == "" {
		return t.route.AdmitTask(ctx, repoport.AdmitTaskParams{
			Intent:   intent,
			Revision: before.Revision,
			Prepared: prepared,
		})
	}
	return t.route.AdmitStop(ctx, repoport.AdmitStopParams{
		Intent:   intent,
		Revision: before.Revision,
		Prepared: prepared,
		Replaced: before.Pending,
	})
}

// A CAS conflict alone is uncertainty. For an exact mutation, only a retained
// different intent proves an operation-key conflict; no receipt is disclosed,
// no absent read authorizes retry, and legacy error behavior stays unchanged.
func (t *turn) admissionFailure(ctx context.Context, intent task.Intent, err error) error {
	if errors.Is(err, domain.ErrBusy) {
		return domain.ErrBusy // Refused inside the update, so nothing was stored.
	}
	if errors.Is(err, domain.ErrFull) {
		// Refused before the write too. Any other ErrUnavailable of the journal
		// does not say that, and stays unknown.
		return domain.ErrUnavailable
	}
	if intent.ExactDispatchID != "" && errors.Is(err, domain.ErrConflict) {
		if original, lookupErr := t.route.FindOperation(ctx, intent.OperationID); lookupErr == nil && original != nil && original.Intent != intent {
			return domain.ErrConflict
		}
	}
	return domain.ErrUnknown
}

// unsent settles a stored effect that never reached its provider, so that it does
// not hold the task and its folder. The caller may be gone by then. What the
// journal cannot store stays unknown.
func (t *turn) unsent(ctx context.Context, intent task.Intent, turn task.Operation) task.Receipt {
	receipt := task.Receipt{
		State: task.Rejected,
		Code:  task.NotSent,
	}
	next, err := turn.Apply(receipt)
	if err == nil {
		err = t.route.FinishTask(context.WithoutCancel(ctx), repoport.FinishTaskParams{
			OperationID: intent.OperationID,
			Receipt:     receipt,
			Task:        next,
		})
	}
	if err != nil {
		t.fence()
		return task.Receipt{State: task.Uncertain}
	}
	return receipt
}

// withheld answers a caller that lost authority after its operation, or the same
// one of a competing caller, was admitted. The effect happened or may have, so
// calling it refused would be false: the caller gets the unknown answer. Only a
// provider refusal is known to have changed nothing.
func withheld(receipt task.Receipt, err error) (none task.Receipt, _ error) {
	if receipt.State == task.Rejected {
		return none, err
	}
	return task.Receipt{State: task.Uncertain}, nil
}

// replay answers a stored operation. Found says that the journal has decided the
// answer: the operation is there, or the journal could not be read.
func (t *turn) replay(ctx context.Context, req capabilityport.HandoffEffect, expectedDispatchID string, expectedReference *task.Reference) (none task.Receipt, found bool, err error) {
	op, err := t.route.FindOperation(ctx, req.OperationID)
	if err != nil {
		return none, true, domain.ErrUnknown
	}
	if op == nil {
		return none, false, nil
	}
	intent := op.Intent
	original := intent.Digest
	intent.Digest = ""
	if intent.TaskID != req.TaskID || intent.Action != req.Action || !exactTargetMatches(intent, expectedDispatchID, expectedReference) || task.Fingerprint(intent, req.Message, expectedDispatchID) != original || intent.Parent != (task.Parent{}) {
		return none, true, domain.ErrConflict
	}
	if err := t.recheck(ctx, op.Intent.Binding); err != nil {
		return none, true, err
	}
	receipt := op.Receipt
	if !op.Settled {
		receipt = task.Receipt{State: task.Uncertain}
	}
	return receipt, true, nil
}

// Exact targets cannot be supplied to legacy replay, or changed after an
// original operation is published. Reference is already part of that intent.
func exactTargetMatches(intent task.Intent, dispatchID string, reference *task.Reference) bool {
	if reference == nil {
		return intent.ExactDispatchID == ""
	}
	return intent.ExactDispatchID == dispatchID && intent.Expected == *reference
}
