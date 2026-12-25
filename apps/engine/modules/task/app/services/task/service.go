package task

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type Service struct {
	journal     repo.Journal
	authority   peer.Authority
	providers   map[task.Provider]client.Provider
	delivery    peer.Delivery
	fingerprint client.Fingerprint
	progress    client.ProgressFactory
	owned       repo.SelectedJournal
	selected    task.AdmissionBinding
}

func New(j repo.Journal, a peer.Authority, providers map[task.Provider]client.Provider, d peer.Delivery, fingerprint client.Fingerprint, progress client.ProgressFactory) (*Service, error) {
	if j == nil || a == nil || fingerprint == nil || progress == nil {
		return nil, task.ErrUnavailable
	}
	copy := make(map[task.Provider]client.Provider, len(providers))
	for k, v := range providers {
		copy[k] = v
	}
	return &Service{journal: j, authority: a, providers: copy, delivery: d, fingerprint: fingerprint, progress: progress}, nil
}

type ResolveQuery struct{ Selection task.Selection }
type ResolveResult struct {
	Binding      task.Binding
	Capabilities task.Capabilities
}

func (s *Service) Resolve(ctx context.Context, req ResolveQuery) (*ResolveResult, error) {
	binding, err := s.authority.Resolve(ctx, req.Selection)
	if err != nil {
		return nil, err
	}
	if !binding.Valid() || binding.Provider != req.Selection.Provider || binding.ProjectID != req.Selection.ProjectID || binding.WorkspaceID != req.Selection.WorkspaceID || binding.ModelAlias != req.Selection.ModelAlias || binding.Effort != req.Selection.Effort {
		return nil, task.ErrIdentity
	}
	provider := s.providers[binding.Provider]
	if provider == nil {
		return nil, task.ErrUnavailable
	}
	caps, err := provider.Supports(ctx, binding)
	if err != nil {
		return nil, err
	}
	if err := s.recheck(ctx, binding); err != nil {
		return nil, err
	}
	return &ResolveResult{binding, caps}, nil
}

type mutationCommand struct {
	OperationID, TaskID, Message string
	Action                       task.Action
}
type mutationResult struct {
	OperationID, TaskID string
	Receipt             task.Receipt
}

func response(op task.Intent, receipt task.Receipt) *mutationResult {
	return &mutationResult{op.OperationID, op.TaskID, receipt}
}
func validRequest(req mutationCommand) bool {
	return task.ID(req.OperationID) && task.ID(req.TaskID) && ((req.Action == task.Cancel && req.Message == "") || (req.Action != task.Cancel && task.Text(req.Message, 32768)))
}

func exactTargetValid(dispatchID string, reference task.Reference) bool {
	return task.ID(dispatchID) && (reference.Complete(task.Codex) || reference.Complete(task.Claude))
}

// Exact targets cannot be supplied to legacy replay, or changed after an
// original operation is published. Reference is already part of that intent.
func exactTargetMatches(intent task.Intent, dispatchID string, reference *task.Reference) bool {
	if reference == nil {
		return intent.ExactDispatchID == ""
	}
	return intent.ExactDispatchID == dispatchID && intent.Expected == *reference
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
func (s *Service) execute(ctx context.Context, req mutationCommand, intent task.Intent, before repo.Snapshot) (*mutationResult, error) {
	return s.executeWithDispatch(ctx, req, intent, before, "")
}
func (s *Service) executeWithDispatch(ctx context.Context, req mutationCommand, intent task.Intent, before repo.Snapshot, expectedDispatchID string) (*mutationResult, error) {
	// Resolve/Supports may await external work. Recheck the authority and the
	// original parent again before publishing any new launch/control intention.
	if err := s.admissible(ctx, intent.Action, intent.Binding, intent.Parent); err != nil {
		return nil, err
	}
	prepared, err := s.prepareAdmission(before.Task, &intent)
	if err != nil {
		return nil, err
	}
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
		next := prepared
		if req.Action == task.Create {
			next.Lifecycle = task.Refused
		}
		closeAdmission(&next)
		if s.journal.Finish(ctx, intent.OperationID, receipt, next) != nil {
			return unknown, nil
		}
		return response(intent, receipt), nil
	}
	provider := s.providers[intent.Binding.Provider]
	var lineage task.Reference
	progress := s.progress(func(ctx context.Context, ref task.Reference) error {
		if !lineage.Extend(ref, intent.Binding.Provider) ||
			(intent.Binding.Provider == task.Claude && (req.Action == task.Create || req.Action == task.Resume) && ref.InvocationID != "" && ref.InvocationID != intent.OperationID) ||
			(req.Action != task.Create && !intent.Expected.SameSession(ref, intent.Binding.Provider)) ||
			((req.Action == task.Message || req.Action == task.Cancel) && ref != intent.Expected) ||
			((req.Action == task.Continue || req.Action == task.Resume) && ref == intent.Expected) {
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
	// authority. Check immediately before Dispatch, including observed dispatch.
	// A withdrawal after publication retains the pending intent as unknown;
	// never settle it as rejection, issue another admission or call the provider.
	// A task without a parent has no such caller, and is told that nothing was sent.
	// That read may also have waited while the journal broke or admission was
	// withdrawn, so the owned route is asked last.
	if s.recheckParent(ctx, intent.Parent) != nil || s.sendable(intent.Action) != nil {
		_ = progress.Close(func() error { return nil })
		if intent.Parent == (task.Parent{}) {
			return s.unsent(ctx, intent, prepared), nil
		}
		return unknown, nil
	}
	var receipt task.Receipt
	var dispatchErr error
	if observed, ok := provider.(client.ObservedProvider); ok {
		if _, enabled := s.journal.(repo.EventJournal); enabled {
			receipt, dispatchErr = observed.DispatchObserved(ctx, client.Dispatch{Intent: intent, Message: req.Message}, recordLineage, s.recordExecution)
		} else {
			receipt, dispatchErr = provider.Dispatch(ctx, client.Dispatch{Intent: intent, Message: req.Message}, recordLineage)
		}
	} else {
		receipt, dispatchErr = provider.Dispatch(ctx, client.Dispatch{Intent: intent, Message: req.Message}, recordLineage)
	}
	// Join in-flight callbacks and seal the operation before reading lineage.
	// A callback failure remains binding even if the provider ignores it.
	progressErr := progress.Close(func() error {
		if (receipt.State == task.Known && !lineage.Extend(receipt.Reference, intent.Binding.Provider)) ||
			(receipt.State == task.Rejected && !receipt.RefusesAfter(req.Action, lineage)) {
			return task.ErrIdentity
		}
		return nil
	})
	if dispatchErr != nil || receipt.State == task.Uncertain || progressErr != nil {
		s.fence()
		return unknown, nil
	}
	next, err := apply(prepared, intent, receipt)
	if err != nil {
		s.fence()
		return unknown, nil
	}
	closeAdmission(&next)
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

// unsent settles a stored effect that never reached its provider, so that it does
// not hold the task and its folder. The caller may be gone by then. What the
// journal cannot store stays unknown.
func (s *Service) unsent(ctx context.Context, intent task.Intent, prepared task.Task) *mutationResult {
	receipt := task.Receipt{State: task.Rejected, Code: task.NotSent}
	next, err := apply(prepared, intent, receipt)
	if err == nil {
		closeAdmission(&next)
		err = s.journal.Finish(context.WithoutCancel(ctx), intent.OperationID, receipt, next)
	}
	if err != nil {
		s.fence()
		return response(intent, task.Receipt{State: task.Uncertain})
	}
	return response(intent, receipt)
}

// admit stores the intent. An operation is pending here only when a stop takes its
// place.
func (s *Service) admit(ctx context.Context, intent task.Intent, before repo.Snapshot, prepared task.Task) (*repo.Admission, error) {
	if before.Pending == "" {
		return s.journal.Admit(ctx, intent, before.Revision, prepared)
	}
	journal, ok := s.journal.(repo.StopJournal)
	if !ok {
		return nil, task.ErrUnsupported
	}
	return journal.AdmitStop(ctx, intent, before.Revision, prepared, before.Pending)
}

// withheld answers a caller that lost authority after its operation, or the same
// one of a competing caller, was admitted. The effect happened or may have, so
// calling it refused would be false: the caller gets the unknown answer. Only a
// provider refusal is known to have changed nothing.
func withheld[T any](unknown *T, receipt task.Receipt, err error) (*T, error) {
	if receipt.State == task.Rejected {
		return nil, err
	}
	return unknown, nil
}
func apply(before task.Task, intent task.Intent, r task.Receipt) (task.Task, error) {
	next := before
	if r.State == task.Rejected {
		if !task.ID(r.Code) {
			return before, task.ErrInvalid
		}
		if intent.Action == task.Create {
			next.Lifecycle = task.Refused
		}
		return next, nil
	}
	if r.State != task.Known || !r.Reference.Complete(intent.Binding.Provider) || (intent.Binding.Provider == task.Claude && (intent.Action == task.Create || intent.Action == task.Resume) && r.Reference.InvocationID != intent.OperationID) {
		return before, task.ErrIdentity
	}
	switch intent.Action {
	case task.Create, task.Continue, task.Resume:
		if !r.Lifecycle.Valid() || r.Lifecycle == task.Unknown || r.Lifecycle == task.Refused || len(r.Result) > 65536 || !validResult(r.Result) {
			return before, task.ErrInvalid
		}
		if intent.Action != task.Create && (!intent.Expected.SameSession(r.Reference, intent.Binding.Provider) || intent.Expected == r.Reference) {
			return before, task.ErrIdentity
		}
		next.Reference, next.Lifecycle, next.Result, next.DispatchID, next.CancelRequested = r.Reference, r.Lifecycle, r.Result, intent.OperationID, false
		next.DeliveryDispatchID = ""
	case task.Message:
		if r.Reference != intent.Expected || r.Lifecycle != task.Running || r.Result != "" || r.CancelRequested {
			return before, task.ErrIdentity
		}
	case task.Cancel:
		if r.Reference != intent.Expected || r.Lifecycle != task.Running || !r.CancelRequested || r.Result != "" {
			return before, task.ErrIdentity
		}
		// Cancellation acknowledgement is only requested, never terminal proof.
		next.CancelRequested = true
	default:
		return before, task.ErrInvalid
	}
	return next, nil
}
func validResult(text string) bool { return text == "" || task.Text(text, 65536) }
func classifiedRead(err error) error {
	if errors.Is(err, task.ErrNotFound) {
		return task.ErrNotFound
	}
	return task.ErrUnknown
}

func (s *Service) recheck(ctx context.Context, binding task.Binding) error {
	err := s.authorized(ctx, binding)
	if err != nil {
		s.fence()
	}
	return err
}

// authorized is recheck without its fence.
func (s *Service) authorized(ctx context.Context, binding task.Binding) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.authority.Recheck(ctx, binding)
}

// permitted asks the authority of the binding for a mutation, before it is stored
// and after. A refusal fences the route, except for a control of a task without a
// parent: its caller is another one each time, and one that is gone must not cost
// the running turn its control.
func (s *Service) permitted(ctx context.Context, action task.Action, binding task.Binding, parent task.Parent) error {
	if parent == (task.Parent{}) && (action == task.Message || action == task.Cancel) {
		return s.authorized(ctx, binding)
	}
	return s.recheck(ctx, binding)
}

// admissible asks both authorities before an intent is stored. The write boundary
// asks again.
func (s *Service) admissible(ctx context.Context, action task.Action, binding task.Binding, parent task.Parent) error {
	if err := s.permitted(ctx, action, binding, parent); err != nil {
		return err
	}
	return s.recheckParent(ctx, parent)
}

// recheckParent is a negative fence for new effects and mutation acknowledgements,
// not a prerequisite for ordinary historical reads. Parentless Tasks keep their
// existing behavior. Binding and parent checks remain independent authorities.
func (s *Service) recheckParent(ctx context.Context, parent task.Parent) error {
	if err := ctx.Err(); err != nil {
		s.fence()
		return err
	}
	if !parent.Valid() {
		s.fence()
		return task.ErrIdentity
	}
	if parent == (task.Parent{}) {
		return nil
	}
	err := s.authority.RecheckParent(ctx, parent)
	if err != nil {
		s.fence()
	}
	return err
}
