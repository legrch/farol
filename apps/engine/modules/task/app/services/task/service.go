package task

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type Service struct {
	journal     repo.TurnJournal
	authority   peer.Authority
	providers   map[task.Provider]client.Provider
	delivery    peer.Delivery
	fingerprint client.Fingerprint
	progress    client.ProgressFactory
	owned       repo.SelectedJournal
	selected    task.AdmissionBinding
}

func New(j repo.TurnJournal, a peer.Authority, providers map[task.Provider]client.Provider, d peer.Delivery, fingerprint client.Fingerprint, progress client.ProgressFactory) (*Service, error) {
	if j == nil || a == nil || fingerprint == nil || progress == nil {
		return nil, task.ErrUnavailable
	}
	copy := make(map[task.Provider]client.Provider, len(providers))
	for k, v := range providers {
		copy[k] = v
	}
	return &Service{journal: j, authority: a, providers: copy, delivery: d, fingerprint: fingerprint, progress: progress}, nil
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

// admit stores the intent. An operation is pending here only when a stop takes its
// place.
func (s *Service) admit(ctx context.Context, intent task.Intent, before repo.Snapshot, prepared task.Task) (*repo.Admission, error) {
	if before.Pending == "" {
		return s.journal.Admit(ctx, intent, before.Revision, prepared)
	}
	return s.journal.AdmitStop(ctx, intent, before.Revision, prepared, before.Pending)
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

// NewOwned is the production constructor seam. Boot supplies a selected route
// from the same concrete owner used by inbound/peers/admission. New remains an
// unowned policy/retained-observation constructor and cannot produce admission.
func NewOwned(j repo.SelectedJournal, a peer.Authority, providers map[task.Provider]client.Provider, d peer.Delivery, fingerprint client.Fingerprint, progress client.ProgressFactory) (*Service, error) {
	if j == nil {
		return nil, task.ErrUnavailable
	}
	selected := j.Selection()
	binding := task.AdmissionBinding{OwnerID: selected.OwnerID, SessionID: selected.SessionID, TaskID: selected.TaskID,
		TaskEpoch: selected.TaskEpoch, ParticipantID: selected.ParticipantID, TurnID: selected.TurnID}
	if !binding.Valid() {
		return nil, task.ErrInvalid
	}
	s, err := New(j, a, providers, d, fingerprint, progress)
	if err != nil {
		return nil, err
	}
	s.owned, s.selected = j, binding
	return s, nil
}

func (s *Service) fence() {
	if s.owned != nil {
		s.owned.Fence()
	}
}

// sendable asks the owned route once more after the last wait before an effect.
func (s *Service) sendable(action task.Action) error {
	if s.owned == nil {
		return nil
	}
	err := s.owned.Sendable(action)
	if err != nil {
		s.fence()
	}
	return err
}

// Turns composes the Task service of one turn that no Chat started over one client,
// for the handoff.
type Turns struct {
	Fingerprint client.Fingerprint
	Progress    client.ProgressFactory
	// Budget keeps the provider inside the deadline its caller fixed.
	Budget capability.Budget
}

var _ capability.HandoffBuild = Turns{}.Build

// Build composes over the client a lifetime opened. Over an effect client the
// service owns the route's admission; over the observing client it replays.
func (t Turns) Build(route repo.SelectedJournal, over client.ProfileClient, authority peer.Authority, effects bool) (capability.HandoffTurn, error) {
	if over == nil || t.Budget == nil {
		return nil, task.ErrUnavailable
	}
	providers := map[task.Provider]client.Provider{task.Codex: t.Budget.Provider(over)}
	var service *Service
	var err error
	if effects {
		service, err = NewOwned(route, authority, providers, nil, t.Fingerprint, t.Progress)
	} else {
		service, err = New(route, authority, providers, nil, t.Fingerprint, t.Progress)
	}
	if err != nil {
		return nil, err
	}
	return turn{service: service, client: over, budget: t.Budget}, nil
}

type turn struct {
	service *Service
	client  client.ProfileClient
	budget  capability.Budget
}

// Apply runs a change on the turn the caller named, or answers a stored one with
// its receipt. A task of Codex is never resumed.
func (t turn) Apply(ctx context.Context, e capability.HandoffEffect) (none task.Receipt, err error) {
	switch e.Action {
	case task.Create:
		out, err := t.service.Create(ctx, CreateCommand{OperationID: e.OperationID, TaskID: e.TaskID, Message: e.Message, Selection: e.Selection})
		if err != nil {
			return none, err
		}
		return out.Receipt, nil
	case task.Continue:
		out, err := t.service.ContinueExact(ctx, ContinueExactCommand{OperationID: e.OperationID, TaskID: e.TaskID, Message: e.Message, ExpectedDispatchID: e.DispatchID})
		if err != nil {
			return none, err
		}
		return out.Receipt, nil
	case task.Message:
		out, err := t.service.MessageExact(ctx, MessageExactCommand{OperationID: e.OperationID, TaskID: e.TaskID, Message: e.Message, ExpectedDispatchID: e.DispatchID})
		if err != nil {
			return none, err
		}
		return out.Receipt, nil
	case task.Cancel:
		out, err := t.service.CancelExact(ctx, CancelExactCommand{OperationID: e.OperationID, TaskID: e.TaskID, ExpectedDispatchID: e.DispatchID, ExpectedReference: e.Expected, Replaces: e.Replaces})
		if err != nil {
			return none, err
		}
		return out.Receipt, nil
	}
	return none, task.ErrUnsupported
}

// The reads take only the execution part of the call: a look that used all of it
// would leave no time to tell what is already known.
func (t turn) Observe(ctx context.Context, binding task.Binding, at task.Reference) (client.Observation, error) {
	execution, cancel := t.budget.Execution(ctx)
	defer cancel()
	return t.client.Observe(execution, binding, at)
}

func (t turn) Lifecycle(ctx context.Context, binding task.Binding, at task.Reference) (task.Lifecycle, error) {
	execution, cancel := t.budget.Execution(ctx)
	defer cancel()
	return t.client.Lifecycle(execution, binding, at)
}

func (t turn) NewTurn(ctx context.Context, binding task.Binding, known task.Reference, messageID string) (string, bool, error) {
	execution, cancel := t.budget.Execution(ctx)
	defer cancel()
	return t.client.NewTurn(execution, binding, known, messageID)
}

func (t turn) Steered(ctx context.Context, binding task.Binding, at task.Reference, messageID string) (bool, error) {
	execution, cancel := t.budget.Execution(ctx)
	defer cancel()
	return t.client.Steered(execution, binding, at, messageID)
}

func (s *Service) control(ctx context.Context, req mutationCommand, expectedDispatchID string) (*mutationResult, error) {
	return s.controlTarget(ctx, req, expectedDispatchID, nil, "")
}

func (s *Service) controlTarget(ctx context.Context, req mutationCommand, expectedDispatchID string, expectedReference *task.Reference, replaces string) (*mutationResult, error) {
	if !validRequest(req) || (req.Action != task.Continue && req.Action != task.Resume && req.Action != task.Message && req.Action != task.Cancel) {
		return nil, task.ErrInvalid
	}
	if replay, found, err := s.replayWithTarget(ctx, req, nil, nil, expectedDispatchID, expectedReference); found {
		return replay, err
	}
	before, err := s.journal.Read(ctx, req.TaskID)
	if err != nil {
		return nil, classifiedRead(err)
	}
	if before == nil {
		return nil, task.ErrNotFound
	}
	if expectedDispatchID != "" && before.Task.DispatchID != expectedDispatchID {
		return nil, task.ErrIdentity
	}
	if expectedReference != nil && before.Task.Reference != *expectedReference {
		return nil, task.ErrIdentity
	}
	if before.Pending != replaces {
		return nil, task.ErrUnknown
	}
	if err := s.admissible(ctx, req.Action, before.Task.Binding, before.Task.Parent); err != nil {
		return nil, err
	}
	provider := s.providers[before.Task.Binding.Provider]
	if provider == nil {
		return nil, task.ErrUnavailable
	}
	caps, err := provider.Supports(ctx, before.Task.Binding)
	if err != nil {
		return nil, err
	}
	if !caps.Supports(req.Action) {
		return nil, task.ErrUnsupported
	}
	if !before.Task.Allows(req.Action, caps) {
		return nil, task.ErrState
	}
	intent := task.Intent{OperationID: req.OperationID, TaskID: req.TaskID, Action: req.Action, Binding: before.Task.Binding, Parent: before.Task.Parent, Expected: before.Task.Reference}
	if expectedReference != nil {
		intent.ExactDispatchID = expectedDispatchID
	}
	return s.executeWithDispatch(ctx, req, intent, *before, expectedDispatchID)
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
	turn, err := current.Prepare(intent, s.selected)
	if err != nil {
		return nil, err
	}
	current, intent = turn.Prepared()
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
	// Both checks may wait. The intention is already durable and pending, so a
	// caller that left meanwhile, a withdrawn authority, or a route that can no
	// longer keep the outcome leaves it unknown, although nothing was sent.
	if !held || ctx.Err() != nil || s.sendable(intent.Action) != nil {
		return unknown, nil
	}
	receipt, err := s.delivery.Send(ctx, current.Parent, req.OperationID, current.Reference, current.Result)
	if err != nil {
		return unknown, nil
	}
	current, err = turn.Apply(receipt)
	if err != nil {
		return unknown, nil
	}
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
