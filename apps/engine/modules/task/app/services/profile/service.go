// Package profile owns Task's backend lifetime: one journal owner per Task ID,
// the original lazy provider clients, turn selection, the dispatch recheck and
// the ordered close. It composes existing owners and holds no lifecycle engine,
// admission epoch producer, account qualification, reconnect or recovery policy.
package profile

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
)

const (
	maxRoutes = 4096
	maxTasks  = 1024
)

// Dependencies are the lifetime's ports and the trusted identity it serves.
type Dependencies struct {
	OwnerID, ProfileID, BackendGeneration string
	// Bound reports that composition still joins this owner, backend and Chat.
	Bound   func() bool
	Journal repo.ProfileJournal
	Clients clientport.ProfileClients
	Chats   peerport.ProfileChats
	Gate    clientport.ProfileGate
	Closed  clientport.ProfileFlag
	// NewFlag returns a fresh atomic flag for one handoff operation.
	NewFlag func() clientport.ProfileFlag
	// Missing reports an absent port, a typed nil included.
	Missing func(any) bool
	// Refuse and Classify express refusals in the composition's vocabulary.
	Refuse   func(code string) error
	Classify func(error) error
}

// Service retains what one lifetime selected. Retained state is written only
// while holding the gate, and the gate is never held across authority, clock,
// verifier, parent or provider calls.
type Service struct {
	d         Dependencies
	tasks     map[string]*owned
	clients   map[clientport.ProfileClient]registration
	routes    []repo.SelectedJournal
	read      *slot
	closeDone chan struct{}
	closeErr  error
	// unclosed keeps the failed closes of clients that were never registered,
	// for Close to report with the others.
	unclosed []error
	// callers are the checks of the handoff operations in flight, turnstile lets
	// one of their changes in at a time, and observer is their one reading client.
	callers   map[string]capability.HandoffCaller
	turnstile chan struct{}
	// evidence holds the one read of a turn's evidence in flight.
	evidence chan struct{}
	observer *bound
}

type owned struct {
	owner     repo.ProfileOwner
	selection clientport.ProfileSelection
	parent    task.Parent
	client    clientport.ProfileClient
	turns     map[task.CurrentBinding]turn
	// served is set for a task that no Chat turn started, and only then.
	served *served
}

type turn struct {
	route      repo.SelectedJournal
	authority  authority
	control    any
	chatHandle string
}

// New is inert: it opens no journal, client or Chat turn.
func New(d Dependencies) *Service {
	return &Service{d: d, tasks: make(map[string]*owned), clients: make(map[clientport.ProfileClient]registration), closeDone: make(chan struct{}),
		callers: make(map[string]capability.HandoffCaller), turnstile: make(chan struct{}, 1), evidence: make(chan struct{}, 1)}
}

// own reports that a publication of this origin belongs to this lifetime.
func (s *Service) own(origin codex.ProfileOrigin) bool {
	return origin != (codex.ProfileOrigin{}) && origin == codex.ProfileOrigin{ProfileID: s.d.ProfileID, BackendGeneration: s.d.BackendGeneration, OwnerID: s.d.OwnerID}
}

func (s *Service) available(ctx context.Context) error {
	if s == nil || ctx == nil || ctx.Err() != nil {
		return task.ErrUnavailable
	}
	if s.d.Closed.Load() {
		return task.ErrUnavailable
	}
	return nil
}

const maxSelections = 4096

// SelectorDependencies are what a Selector needs beyond its lifetime.
type SelectorDependencies struct {
	Surface capability.ProfileSurface
	Gate    clientport.ProfileGate
	NewID   func() (string, error)
	ValidID func(string) bool
}

// Selector mints facade scopes, not Task execution admissions. The existing
// owner and journal still perform every admission and dispatch CAS. It neither
// restores scopes from disk nor selects or replaces a provider client.
type Selector struct {
	profile *Service
	d       SelectorDependencies
	turns   map[string]*selection
}

type selection struct {
	turn      capability.ProfileTurn
	chat      peerport.ProfileChatBinding
	route     repo.SelectedJournal
	selecting bool
	advanced  bool
}

// NewSelector refuses a lifetime that is absent or already closed.
func NewSelector(profile *Service, d SelectorDependencies) (*Selector, error) {
	if profile == nil {
		return nil, task.ErrUnavailable
	}
	if profile.available(context.Background()) != nil {
		return nil, profile.d.Refuse("TASK_RUNTIME_OWNER_UNAVAILABLE")
	}
	return &Selector{profile: profile, d: d, turns: make(map[string]*selection)}, nil
}

// Ready refuses a selection over a withdrawn lifetime, and one through a
// selector that was never built. Such a selector has no lifetime to name a code
// with, so it refuses with the bare domain error.
func (s *Selector) Ready(ctx context.Context) error {
	if s == nil || s.profile == nil {
		return task.ErrInvalid
	}
	if ctx == nil {
		return s.profile.d.Refuse("TASK_RUNTIME_INPUT_INVALID")
	}
	return s.profile.available(ctx)
}

// maxCapacity bounds the profile-wide capacity a workflow may be captured with.
const maxCapacity = 1024

// WorkflowDependencies are what a captured workflow reaches beyond its lifetime.
type WorkflowDependencies struct {
	Composer capability.WorkflowComposer
	Chats    peerport.WorkflowChats
	Stores   repo.WorkflowStores
	Controls capability.WorkflowControls
	Runners  capability.WorkflowRunners
}

// Workflow runs finite plans over ALREADY selected Task turns. It borrows the
// lifetime's journal, controls and initiating Chat turn, grants no selection,
// account, provider or storage authority, and owns no engine, client, scheduler
// or close operation.
type Workflow struct {
	profile *Service
	d       WorkflowDependencies
	store   repo.WorkflowStore
	runner  capability.WorkflowRunner
	parent  task.Parent
	chat    peerport.WorkflowChat
	turns   map[string]captured
	order   []string
}

// captured is one Task's association at the instant of capture.
type captured struct {
	owner    repo.ProfileOwner
	scope    task.CurrentBinding
	selected turn
	original map[task.CurrentBinding]any
	binding  task.Binding
}

// ready refuses a workflow whose lifetime, Chat turn, store or captured
// associations are no longer the originals. It compares handles by identity.
func (w *Workflow) ready(ctx context.Context) error {
	if w == nil || w.profile == nil || w.store == nil || len(w.turns) == 0 {
		return wf.ErrWorkflowUnavailable
	}
	if err := w.profile.available(ctx); err != nil {
		return err
	}
	chat, err := w.d.Chats(w.chat.ID)
	if err != nil || chat.Conversation != w.chat.Conversation || chat.Binding != w.chat.Binding {
		return wf.ErrWorkflowIdentity
	}
	current, ok := w.d.Stores()
	if !ok || current != w.store {
		return wf.ErrWorkflowIdentity
	}
	w.profile.d.Gate.Lock()
	defer w.profile.d.Gate.Unlock()
	for id, held := range w.turns {
		record := w.profile.tasks[id]
		if record == nil || record.owner != held.owner || record.parent != w.parent || record.selection.Binding() != held.binding {
			return wf.ErrWorkflowIdentity
		}
		t, ok := record.turns[held.scope]
		if !ok || t.control != held.selected.control || t.route != held.selected.route || t.authority.parent != held.selected.authority.parent || t.chatHandle != w.chat.ID {
			return wf.ErrWorkflowIdentity
		}
	}
	return w.profile.available(ctx)
}

// stored checks that the retained plan of an ID belongs to this workflow.
func (w *Workflow) stored(ctx context.Context, id string) error {
	if err := w.ready(ctx); err != nil {
		return err
	}
	plan, err := w.store.Plan(ctx, id)
	if err != nil {
		return err
	}
	if _, err = w.admit(plan); err != nil {
		return err
	}
	return w.ready(ctx)
}

// Joined is the store the workflow captured. No production code calls it; tests,
// composition's included, are the only readers.
func (w *Workflow) Joined() repo.WorkflowStore { return w.store }

// Recheck reads every captured turn's own parent. The retained parent peers
// already own their original Chat facade and binding; IDs or a newly looked-up
// parent are never substitutes.
func (w *Workflow) Recheck(ctx context.Context, requested wf.Parent) error {
	if err := w.ready(ctx); err != nil {
		return err
	}
	if requested != wf.Parent(w.parent) {
		return wf.ErrWorkflowIdentity
	}
	seen := make(map[peerport.ProfileParent]bool)
	for _, id := range w.order {
		peer := w.turns[id].selected.authority.parent
		if !seen[peer] {
			if err := peer.RecheckParent(ctx, task.Parent(requested)); err != nil {
				return err
			}
			seen[peer] = true
		}
	}
	return w.ready(ctx)
}

// Selected is the captured current control of a Task.
func (w *Workflow) Selected(ctx context.Context, id string) (any, error) {
	if err := w.ready(ctx); err != nil {
		return nil, err
	}
	held, ok := w.turns[id]
	if !ok {
		return nil, wf.ErrWorkflowIdentity
	}
	return held.selected.control, nil
}

// Original is the control of the turn that issued an operation, for reading it.
func (w *Workflow) Original(ctx context.Context, id, operation string) (any, error) {
	if err := w.ready(ctx); err != nil {
		return nil, err
	}
	held, ok := w.turns[id]
	if !ok {
		return nil, wf.ErrWorkflowIdentity
	}
	op, err := w.store.Lookup(ctx, operation)
	if err != nil {
		return nil, wf.ErrWorkflowUnknown
	}
	if err = w.ready(ctx); err != nil {
		return nil, err
	}
	if op == nil {
		// Only the original facade's TASK_NOT_FOUND read can prove absence.
		return held.selected.control, nil
	}
	intent := op.Intent
	if intent.TaskID != id || intent.Binding != held.binding || intent.Parent != w.parent {
		return nil, wf.ErrWorkflowIdentity
	}
	a := intent.Admission
	scope := task.CurrentBinding{OwnerID: a.OwnerID, SessionID: a.SessionID, TaskID: a.TaskID, TaskEpoch: a.TaskEpoch, ParticipantID: a.ParticipantID, TurnID: a.TurnID}
	control, ok := held.original[scope]
	if !ok {
		return nil, wf.ErrWorkflowIdentity
	}
	return control, nil
}

// Resolve answers a selection from the captured turn that matches it. Matching
// Tasks with different bindings are ambiguous; with one binding the last capture
// answers.
func (w *Workflow) Resolve(ctx context.Context, in capability.WorkflowSelection) (any, error) {
	if err := w.ready(ctx); err != nil {
		return nil, err
	}
	var match *captured
	for _, id := range w.order {
		value := w.turns[id]
		b := value.binding
		if string(b.Provider) == in.Provider && b.ProjectID == in.ProjectID && b.WorkspaceID == in.WorkspaceID && b.ModelAlias == in.ModelAlias && b.Effort == in.Effort {
			if match != nil && match.binding != value.binding {
				return nil, wf.ErrWorkflowIdentity
			}
			match = &value
		}
	}
	if match == nil {
		return nil, wf.ErrWorkflowIdentity
	}
	binding, answer, err := w.d.Controls.Resolve(ctx, match.selected.control, in)
	if err != nil {
		return nil, err
	}
	if binding == nil || *binding != match.binding {
		return nil, wf.ErrWorkflowIdentity
	}
	if err = w.ready(ctx); err != nil {
		return nil, err
	}
	return answer, nil
}

var (
	_ capability.WorkflowRoutes  = (*Workflow)(nil)
	_ capability.WorkflowParents = (*Workflow)(nil)
)

// Failure carries a public task code. Composition uses it too, so a refusal
// keeps its code and type through every adapter.
type Failure struct{ Code string }

func (e *Failure) Error() string { return e.Code }

// Refused says that a composition failure is a plain refusal, so that nothing of
// it is left in doubt. Whoever composes over this package asks it by that name
// without importing it.
func (e *Failure) Refused() bool { return e.Code != "TASK_RUNTIME_OUTCOME_UNKNOWN" }

// RuntimeFailure is the composition refusal of a Task error.
func RuntimeFailure(err error) error {
	code := "TASK_RUNTIME_UNAVAILABLE"
	switch {
	case errors.Is(err, task.ErrInvalid):
		code = "TASK_RUNTIME_INPUT_INVALID"
	case errors.Is(err, task.ErrIdentity):
		code = "TASK_RUNTIME_IDENTITY_MISMATCH"
	case errors.Is(err, task.ErrUnknown):
		code = "TASK_RUNTIME_OUTCOME_UNKNOWN"
	case errors.Is(err, task.ErrUnsupported):
		code = "TASK_RUNTIME_CAPABILITY_UNAVAILABLE"
	}
	return &Failure{code}
}

// Refuse is the composition refusal of a public code.
func Refuse(code string) error { return &Failure{code} }

// Held reads what composition's holder retains. An absent holder retains
// nothing.
func Held[H, V any](holder *H, read func(*H) V) (held V) {
	if holder != nil {
		held = read(holder)
	}
	return held
}

// Bound reports that this desktop peer, owner and Chat registry still name one
// backend.
func Bound[P comparable](peer P, owner string, chat Registry[P], judges Judges[P]) bool {
	return judges.Peer(peer) == nil && judges.Owner(owner) && !judges.Missing(chat) && chat.Peer() == peer && chat.Owner() == owner
}

// Registry is the identity of the Chat registry a lifetime is joined to. P is the
// desktop peer as composition names it.
type Registry[P comparable] interface {
	Peer() P
	Owner() string
}

// Judges are composition's checks of an identity. Missing reports an absent
// registry, a typed nil included.
type Judges[P comparable] struct {
	Peer    func(P) error
	Owner   func(string) bool
	Missing func(any) bool
}

// authority withdraws a turn's delegated authority with its lifetime and joins
// the initiating parent selected for that turn to the parent check.
type authority struct {
	profile  *Service
	delegate peerport.Authority
	parent   peerport.ProfileParent
}

func (a authority) Resolve(ctx context.Context, s task.Selection) (task.Binding, error) {
	if err := a.profile.available(ctx); err != nil {
		return task.Binding{}, err
	}
	b, err := a.delegate.Resolve(ctx, s)
	if err != nil {
		return task.Binding{}, err
	}
	if err = a.profile.available(ctx); err != nil {
		return task.Binding{}, err
	}
	return b, nil
}

func (a authority) Recheck(ctx context.Context, b task.Binding) error {
	if err := a.profile.available(ctx); err != nil {
		return err
	}
	if err := a.delegate.Recheck(ctx, b); err != nil {
		return err
	}
	return a.profile.available(ctx)
}

func (a authority) RecheckParent(ctx context.Context, parent task.Parent) error {
	if err := a.profile.available(ctx); err != nil {
		return err
	}
	if err := a.delegate.RecheckParent(ctx, parent); err != nil {
		return err
	}
	if err := a.parent.RecheckParent(ctx, parent); err != nil {
		return err
	}
	return a.profile.available(ctx)
}

// Evidence reads an ended turn over a client of its own: a reply too large for
// its transport must cost neither a running turn's control nor the other reads.
// The client is registered like every other, so Close ends a read in flight.
//
// One such read runs at a time, since each has its own Codex connection, and
// another is given up at once. A client that does not close keeps the place for
// the rest of the lifetime, so that such clients do not add up.
func (h *Handoff) Evidence(ctx context.Context, in capability.HandoffScope, at task.Reference) (task.TurnEvidence, error) {
	s := h.profile
	if err := s.seal(ctx, &in); err != nil {
		return task.TurnEvidence{}, err
	}
	select {
	case s.evidence <- struct{}{}:
	default:
		return task.TurnEvidence{}, task.ErrUnavailable
	}
	free := true
	defer func() {
		if free {
			<-s.evidence
		}
	}()
	// What is opened here is closed also when the call is gone.
	lasting := context.WithoutCancel(ctx)
	selected := &bound{scope: in.Turn, grant: in.Grant}
	s.d.Gate.Lock()
	if s.d.Closed.Load() {
		s.d.Gate.Unlock()
		return task.TurnEvidence{}, task.ErrUnavailable
	}
	err := selected.open(lasting, s, false)
	if err == nil {
		s.clients[selected.client] = registration{purpose: handoffEvidence}
	}
	s.d.Gate.Unlock()
	if err != nil {
		return task.TurnEvidence{}, err
	}
	client := selected.client
	// One that does not close stays registered for Close to report. What it read
	// is no less read.
	defer func() { free = s.release(lasting, client) == nil }()
	return client.Evidence(ctx, selected.grant.Selection.Binding(), at)
}

// handoffEvidence names a client that reads one turn's evidence.
const handoffEvidence = "handoffEvidence"

// slot seals the source and exact reference for the lifetime. Its client is
// registered only after reader construction. Failed claims keep their error.
type slot struct {
	source, snapshot, selected, reader any
	err                                error
}

// Reads hands the selected-read service one lifetime and the publication that
// is claimed from it over the service's own scratch.
type Reads struct {
	// Published reports that composition holds a publication at all.
	Published bool
	// Open opens the lifetime and returns the claim over a scratch. It answers
	// no lifetime when none was opened.
	Open func() (*Service, func(store.SelectedScratch) Read, error)
	// Port shapes the reader a claim hands back.
	Port     func(any) clientport.SelectedReader
	lifetime *Service
	claim    func(store.SelectedScratch) Read
}

var (
	_ capability.SelectedProfiles = (*Reads)(nil)
	_ capability.SelectedSource   = (*Reads)(nil)
)

// OpenSelected opens nothing without a publication. A lifetime returned beside
// an error is still retained, so the caller closes it.
func (r *Reads) OpenSelected(context.Context) (capability.SelectedSource, error) {
	if !r.Published {
		return nil, task.ErrUnavailable
	}
	lifetime, claim, err := r.Open()
	if lifetime == nil {
		return nil, err
	}
	r.lifetime, r.claim = lifetime, claim
	return r, err
}

// Select claims the lifetime's one read over this scratch and says whether a
// refusal preceded any provider client attempt.
func (r *Reads) Select(ctx context.Context, root store.SelectedScratch) (capability.SelectedSelection, error) {
	source := r.claim(root)
	_, err := source.Claim(ctx, ClaimCommand{})
	reader := source.Reader
	selected := capability.SelectedSelection{Reader: r.Port(reader)}
	claim, _ := r.lifetime.Unattempted(ctx, UnattemptedQuery{Selected: reader != nil, Failure: err})
	selected.Unattempted = claim.Unattempted
	return selected, err
}

// Close retires the lifetime that was opened for the read.
func (r *Reads) Close(ctx context.Context) error {
	_, err := r.lifetime.Close(ctx, CloseCommand{})
	return err
}

// handoffRead marks the observing client among the owned ones.
const handoffRead = "handoff-read"

// Handoff serves the tasks of one lifetime that no Chat turn started. Several
// may share a lifetime: claims, the turnstile and the clients are the lifetime's.
type Handoff struct {
	profile *Service
	build   capability.HandoffBuild
}

var _ capability.HandoffLifetime = (*Handoff)(nil)

// served is what a lifetime keeps for one such task beside its owner.
type served struct {
	// operation is the effect in flight, empty between effects.
	operation string
	// sent says a write of it passed its last check: what follows records what
	// was sent, and only the grant is asked for that.
	sent clientport.ProfileFlag
	// The effect client is pinned to one exact run.
	active *bound
	// spent is the latest epoch of a turn that was forgotten.
	spent uint64
	// ended is the last turn whose end a closed client was told. The journal may
	// lack that report, and Codex may list the turn as running for a while.
	ended task.Reference
}

// A bound client belongs to one run. A later publication may refresh its
// authority only for the same scope and the same provider selection.
type bound struct {
	scope  task.CurrentBinding
	grant  *capability.HandoffGrant
	client clientport.ProfileClient
}

func (b *bound) matches(in capability.HandoffScope) bool {
	return b.scope == in.Turn && b.grant.Selection == in.Grant.Selection
}

func NewHandoff(s *Service, build capability.HandoffBuild) (*Handoff, error) {
	if s == nil || build == nil || s.d.NewFlag == nil {
		return nil, task.ErrUnavailable
	}
	return &Handoff{profile: s, build: build}, nil
}

func (h *Handoff) Claim(operationID string, caller capability.HandoffCaller) (func(), error) {
	s := h.profile
	if !task.ID(operationID) || caller == nil {
		return nil, task.ErrInvalid
	}
	s.d.Gate.Lock()
	defer s.d.Gate.Unlock()
	if s.d.Closed.Load() {
		return nil, task.ErrUnavailable
	}
	if s.callers[operationID] != nil {
		return nil, capability.ErrHandoffHeld
	}
	s.callers[operationID] = caller
	return func() {
		s.d.Gate.Lock()
		defer s.d.Gate.Unlock()
		delete(s.callers, operationID)
	}, nil
}

func (h *Handoff) Claimed(operationID string) bool {
	s := h.profile
	s.d.Gate.Lock()
	defer s.d.Gate.Unlock()
	return s.callers[operationID] != nil
}

func (h *Handoff) Hold(ctx context.Context) (func(), error) {
	s := h.profile
	if err := s.available(ctx); err != nil {
		return nil, err
	}
	select {
	case s.turnstile <- struct{}{}:
	case <-ctx.Done():
		return nil, task.ErrUnavailable
	}
	// The wait may have outlived the lifetime.
	if err := s.available(ctx); err != nil {
		<-s.turnstile
		return nil, err
	}
	return func() { <-s.turnstile }, nil
}

func (h *Handoff) TryHold(ctx context.Context) func() {
	s := h.profile
	if s.available(ctx) != nil {
		return nil
	}
	select {
	case s.turnstile <- struct{}{}:
		return func() { <-s.turnstile }
	default:
		return nil
	}
}

func (h *Handoff) Dispatch(ctx context.Context, in capability.HandoffScope, effect capability.HandoffEffect) (task.Receipt, error) {
	s := h.profile
	if err := s.seal(ctx, &in); err != nil {
		return task.Receipt{}, err
	}
	if !in.Grant.Control {
		return task.Receipt{}, task.ErrUnsupported
	}
	if effect.OperationID == "" || effect.TaskID != in.Turn.TaskID {
		return task.Receipt{}, task.ErrInvalid
	}
	ctx = context.WithoutCancel(ctx)
	if effect.Action == task.Continue {
		in.Turn.TaskEpoch = s.epoch(in.Turn)
	}
	record, fresh, err := s.enter(in, effect.OperationID)
	if err != nil {
		return task.Receipt{}, err
	}
	receipt, reused, err := h.effect(ctx, in, record, effect)
	receipt, kept, err := s.outcome(ctx, effect.OperationID, receipt, err)
	if effect.Action == task.Cancel && reused && kept == task.Nothing {
		// The client of the running turn may be the reason, and a turn must be
		// stoppable without it. Nothing is stored, so nothing is sent twice.
		s.drop(ctx, record)
		receipt, _, err = h.effect(ctx, in, record, effect)
		receipt, kept, err = s.outcome(ctx, effect.OperationID, receipt, err)
	}
	// Only a client whose effect was settled is used again: why another one never
	// began is not known, and one that lost an answer, or was not let send, takes
	// no further effect. Nor does one that refused a stop: what it holds may be the
	// reason, and the next press must not meet it again.
	if kept != task.Settled || receipt.Code == task.NotSent || effect.Action == task.Cancel && receipt.State == task.Rejected {
		s.drop(ctx, record)
	}
	s.leave(record, in.Turn, kept == task.Nothing && (effect.Action == task.Create || effect.Action == task.Continue), fresh && effect.Action == task.Create)
	return receipt, err
}

// effect runs over the task's own client, opened now unless it has one that the
// grant still covers. Reused says that it had.
func (h *Handoff) effect(ctx context.Context, in capability.HandoffScope, record *owned, effect capability.HandoffEffect) (receipt task.Receipt, reused bool, err error) {
	s := h.profile
	s.retire(ctx, in, record)
	if effect.Action == task.Cancel && s.over(record, effect.Expected) {
		return task.Receipt{}, false, task.ErrState
	}
	turn, reused, err := h.prepareEffect(ctx, in, record)
	if err != nil {
		return task.Receipt{}, reused, err
	}
	receipt, err = turn.Apply(ctx, effect)
	return receipt, reused, err
}

func (h *Handoff) prepareEffect(ctx context.Context, in capability.HandoffScope, record *owned) (capability.HandoffTurn, bool, error) {
	s := h.profile
	s.d.Gate.Lock()
	defer s.d.Gate.Unlock()
	reused := record.served.active != nil
	selected := record.turns[in.Turn]
	turn, err := h.prepare(ctx, in, &record.served.active, selected.route, selected.authority, true)
	return turn, reused, err
}

// prepare builds the inert turn under the gate. Only a complete route may
// publish its client. The write guard retains this exact association.
func (h *Handoff) prepare(ctx context.Context, in capability.HandoffScope, slot **bound, route repo.SelectedJournal, auth authority, effects bool) (capability.HandoffTurn, error) {
	s := h.profile
	if s.d.Closed.Load() {
		return nil, task.ErrUnavailable
	}
	selected := *slot
	if selected == nil {
		selected = &bound{scope: in.Turn, grant: in.Grant}
		if err := selected.open(ctx, s, effects); err != nil {
			return nil, err
		}
		defer s.closeUnregistered(ctx, selected.client)
	}
	turn, err := h.build(route, selected.client, auth, effects)
	if err != nil {
		return nil, err
	}
	if *slot == nil {
		purpose := handoffRead
		if effects {
			purpose = in.Turn.TaskID
		}
		s.clients[selected.client] = registration{purpose: purpose}
		*slot = selected
	}
	selected.grant = in.Grant
	return turn, nil
}

func (h *Handoff) Read(ctx context.Context, in capability.HandoffScope, read func(context.Context, capability.HandoffTurn, repo.SelectedJournal) error) error {
	if err := h.profile.seal(ctx, &in); err != nil {
		return err
	}
	reused, err := h.observe(ctx, in, read)
	if reused && errors.Is(err, task.ErrUnknown) && ctx.Err() == nil {
		// The client may have lost its connection long before this call.
		_, err = h.observe(ctx, in, read)
	}
	return err
}

type observation struct {
	turn     capability.HandoffTurn
	route    repo.SelectedJournal
	selected *bound
	reused   bool
}

func (h *Handoff) borrow(ctx context.Context, in capability.HandoffScope) (observation, error) {
	s := h.profile
	var stale clientport.ProfileClient
	defer func() { _ = s.release(ctx, stale) }()
	s.d.Gate.Lock()
	defer s.d.Gate.Unlock()
	record, _, err := s.serve(in)
	if err != nil {
		return observation{}, err
	}
	if s.observer != nil && !s.observer.matches(in) {
		if s.clients[s.observer.client].borrowers == 0 {
			stale = s.observer.client
		}
		s.observer = nil
	}
	held := observation{route: record.turns[in.Turn].route, reused: s.observer != nil}
	held.turn, err = h.prepare(ctx, in, &s.observer, held.route, s.asking(in.Grant, in.Turn.TaskID, ""), false)
	if err == nil {
		held.selected = s.observer
		entry := s.clients[held.selected.client]
		entry.borrowers++
		s.clients[held.selected.client] = entry
	}
	return held, err
}

// observe runs read once. Reused says that the client was there before.
func (h *Handoff) observe(ctx context.Context, in capability.HandoffScope, read func(context.Context, capability.HandoffTurn, repo.SelectedJournal) error) (reused bool, err error) {
	lasting := context.WithoutCancel(ctx)
	held, err := h.borrow(lasting, in)
	if err != nil {
		return held.reused, err
	}
	defer func() { h.profile.giveBack(lasting, held.selected, errors.Is(err, task.ErrUnknown)) }()
	return held.reused, read(ctx, held.turn, held.route)
}

// Only the last borrower retires a detached observer. Close waits for nobody:
// it ends a read that still runs, and release leaves the client to it.
func (s *Service) giveBack(ctx context.Context, selected *bound, lost bool) {
	s.d.Gate.Lock()
	if lost && s.observer == selected {
		s.observer = nil
	}
	entry := s.clients[selected.client]
	entry.borrowers--
	s.clients[selected.client] = entry
	retire := entry.borrowers == 0 && s.observer != selected
	s.d.Gate.Unlock()
	if retire {
		_ = s.release(ctx, selected.client)
	}
}

func (h *Handoff) Standing(ctx context.Context, scope task.CurrentBinding) (live bool) {
	s := h.profile
	s.d.Gate.Lock()
	record := s.tasks[scope.TaskID]
	var route repo.SelectedJournal
	if record != nil && record.served != nil {
		route = record.turns[scope].route
	}
	s.d.Gate.Unlock()
	if route == nil {
		return false
	}
	err := route.WithCurrent(ctx, func(current *task.CurrentBinding) error {
		live = current != nil && *current == scope
		return nil
	})
	return live && err == nil
}

// seal takes a private copy before any wait on the lifetime gate. A caller
// changing its publication cannot change a client or a pending effect.
func (s *Service) seal(ctx context.Context, in *capability.HandoffScope) error {
	if err := s.available(ctx); err != nil {
		return err
	}
	b, g := in.Turn, in.Grant
	admission := task.AdmissionBinding{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID}
	if g == nil || !admission.Valid() || s.d.Missing(g.Selection) || s.d.Missing(g.Authority) {
		return task.ErrInvalid
	}
	grant := *g
	in.Grant = &grant
	binding := grant.Selection.Binding()
	if !s.own(grant.Origin) || b.OwnerID != s.d.OwnerID || !binding.Valid() || binding.Provider != task.Codex || binding.ProfileID != s.d.ProfileID || !s.d.Bound() {
		return task.ErrIdentity
	}
	if !grant.See || s.d.Clients == nil || s.d.Journal == nil || s.d.Journal.Unreadable() {
		return task.ErrUnavailable
	}
	return nil
}

// serve finds or makes the record and the route of a turn. A task keeps its one
// owner for the lifetime. The caller holds the gate.
func (s *Service) serve(in capability.HandoffScope) (record *owned, fresh bool, err error) {
	if s.d.Closed.Load() {
		return nil, false, task.ErrUnavailable
	}
	b := in.Turn
	if record = s.tasks[b.TaskID]; record != nil {
		if record.served == nil || record.selection.Binding() != in.Grant.Selection.Binding() {
			return nil, false, task.ErrIdentity
		}
	} else {
		if len(s.tasks) >= maxTasks {
			return nil, false, task.ErrUnavailable
		}
		owner, err := s.d.Journal.Owner(b.TaskID)
		if err != nil {
			return nil, false, err
		}
		record, fresh = &owned{owner: owner, selection: in.Grant.Selection, turns: make(map[task.CurrentBinding]turn), served: &served{}}, true
	}
	if _, exists := record.turns[b]; !exists {
		if len(s.routes) >= maxRoutes {
			return nil, false, task.ErrUnavailable
		}
		route, err := record.owner.Select(b)
		if err != nil {
			return nil, false, err
		}
		record.turns[b] = turn{route: route}
		s.routes = append(s.routes, route)
	}
	s.tasks[b.TaskID] = record
	return record, fresh, nil
}

// epoch is the next one for a turn that is to start. An attempt that stored
// nothing may have closed its own, so none is used twice in a run.
func (s *Service) epoch(b task.CurrentBinding) uint64 {
	s.d.Gate.Lock()
	defer s.d.Gate.Unlock()
	next := b.TaskEpoch
	if record := s.tasks[b.TaskID]; record != nil && record.served != nil {
		next = max(next, record.served.spent+1)
		for used := range record.turns {
			next = max(next, used.TaskEpoch+1)
		}
	}
	return next
}

// enter begins the one effect a task may have in flight. That none is sent while
// the outcome of another is unknown is the journal's rule: it admits no second
// pending operation, in this run or a later one.
func (s *Service) enter(in capability.HandoffScope, operation string) (*owned, bool, error) {
	s.d.Gate.Lock()
	defer s.d.Gate.Unlock()
	if s.callers[operation] == nil {
		return nil, false, task.ErrUnavailable
	}
	record, fresh, err := s.serve(in)
	if err != nil {
		return nil, false, err
	}
	if record.served.operation != "" {
		return nil, false, task.ErrUnavailable
	}
	record.served.operation, record.served.sent = operation, s.d.NewFlag()
	selected := record.turns[in.Turn]
	selected.authority = s.asking(in.Grant, in.Turn.TaskID, operation)
	record.turns[in.Turn] = selected
	return record, fresh, nil
}

// outcome tells what became of an effect, asking the journal unless the answer
// is already a known one.
func (s *Service) outcome(ctx context.Context, operation string, receipt task.Receipt, err error) (task.Receipt, task.Kept, error) {
	if err == nil && receipt.State == task.Known {
		return receipt, task.Settled, nil
	}
	op, lookup := s.d.Journal.Lookup(ctx, operation)
	var journaled *task.Journaled
	if op != nil {
		journaled = &task.Journaled{Receipt: op.Receipt, Settled: op.Settled}
	}
	return task.Outcome(err, journaled, lookup, errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled))
}

// leave ends an effect. A turn that never began is forgotten, for its route
// serves nothing more. Its task goes with it only when that was never created:
// one the journal has may be read right now over a route of the same owner.
func (s *Service) leave(record *owned, scope task.CurrentBinding, unbegun, uncreated bool) {
	s.d.Gate.Lock()
	defer s.d.Gate.Unlock()
	record.served.operation, record.served.sent = "", nil
	if !unbegun {
		return
	}
	route := record.turns[scope].route
	s.routes = slices.DeleteFunc(s.routes, func(r repo.SelectedJournal) bool { return r == route })
	delete(record.turns, scope)
	record.served.spent = max(record.served.spent, scope.TaskEpoch)
	if uncreated {
		delete(s.tasks, scope.TaskID)
	}
}

// drop closes the client of a task once nothing is in flight over it.
func (s *Service) drop(ctx context.Context, record *owned) {
	s.d.Gate.Lock()
	selected := record.served.active
	record.served.active = nil
	s.d.Gate.Unlock()
	if selected != nil {
		s.part(ctx, record, selected.client)
	}
}

// part closes a client its task has given up, and keeps what it was told of an end.
func (s *Service) part(ctx context.Context, record *owned, client clientport.ProfileClient) {
	_ = s.release(ctx, client)
	if at := client.Ended(); at != (task.Reference{}) {
		s.d.Gate.Lock()
		record.served.ended = at
		s.d.Gate.Unlock()
	}
}

// over says that a client of the task, this one or one before, was told that
// exactly this turn ended.
func (s *Service) over(record *owned, turn task.Reference) bool {
	s.d.Gate.Lock()
	selected, before := record.served.active, record.served.ended
	s.d.Gate.Unlock()
	return turn != (task.Reference{}) && (before == turn || selected != nil && selected.client.Ended() == turn)
}

// retire closes, before an effect, this task's client when the grant was renewed
// since, and the idle ones of other tasks. A client with an effect in flight
// stays. One that does not close holds nothing back: only an effect in flight
// passes the write boundary.
func (s *Service) retire(ctx context.Context, in capability.HandoffScope, record *owned) {
	s.d.Gate.Lock()
	idle := map[*owned]clientport.ProfileClient{}
	for _, other := range s.tasks {
		if other.served == nil || other.served.active == nil {
			continue
		}
		if other == record && !other.served.active.matches(in) || other != record && other.served.operation == "" {
			idle[other] = other.served.active.client
			other.served.active = nil
		}
	}
	s.d.Gate.Unlock()
	for other, client := range idle {
		s.part(ctx, other, client)
	}
}

// A registration stays with the client until its cleanup succeeds. Close
// joins an in-flight retirement and reports its one outcome.
type registration struct {
	purpose   string
	retiring  *retirement
	borrowers int
}

type retirement struct {
	done chan struct{}
	err  error
}

func (s *Service) release(ctx context.Context, client clientport.ProfileClient) error {
	if client == nil {
		return nil
	}
	s.d.Gate.Lock()
	entry, registered := s.clients[client]
	if !registered {
		s.d.Gate.Unlock()
		return nil
	}
	if end := entry.retiring; end != nil {
		s.d.Gate.Unlock()
		<-end.done
		return end.err
	}
	if s.d.Closed.Load() || entry.borrowers != 0 {
		s.d.Gate.Unlock()
		return task.ErrUnavailable
	}
	end := &retirement{done: make(chan struct{})}
	entry.retiring = end
	s.clients[client] = entry
	s.d.Gate.Unlock()

	end.err = client.Close(ctx)
	s.d.Gate.Lock()
	if end.err == nil {
		delete(s.clients, client)
	}
	close(end.done)
	s.d.Gate.Unlock()
	return end.err
}

// Only inert clients can be unregistered. Close them under the gate so the
// lifetime cannot finish before their cleanup, even on a failed Open.
func (s *Service) closeUnregistered(ctx context.Context, client clientport.ProfileClient) {
	if client == nil || s.clients[client].purpose != "" {
		return
	}
	if err := client.Close(context.WithoutCancel(ctx)); err != nil {
		s.unclosed = append(s.unclosed, err)
	}
}

// open constructs an inert client. The caller registers it after composition.
func (b *bound) open(ctx context.Context, s *Service, effects bool) error {
	client, err := s.d.Clients.Open(b.grant.Selection, func(ctx context.Context, binding task.Binding) error {
		s.d.Gate.Lock()
		grant := b.grant
		s.d.Gate.Unlock()
		return s.asking(grant, "", "").Recheck(ctx, binding)
	}, func(ctx context.Context, intent task.Intent) error {
		if !effects {
			return task.ErrUnsupported
		}
		return s.recheckDispatch(ctx, intent, b)
	})
	if err != nil || client == nil || s.clients[client].purpose != "" {
		s.closeUnregistered(ctx, client)
		if errors.Is(err, task.ErrUnknown) {
			return task.ErrUnknown
		}
		return task.ErrUnavailable
	}
	b.client = client
	return nil
}

// asking joins the grant to the caller of an operation: both are asked where a
// Chat task asks its authority, the caller alone where it asks its parent. A
// read names no operation; whoever asks for it checks the caller around it.
func (s *Service) asking(grant *capability.HandoffGrant, taskID, operation string) authority {
	return authority{profile: s, delegate: granted{s, grant, taskID, operation}, parent: participant{s, operation}}
}

type granted struct {
	profile           *Service
	grant             *capability.HandoffGrant
	taskID, operation string
}

var _ peerport.Authority = granted{}

func (g granted) Resolve(ctx context.Context, selection task.Selection) (task.Binding, error) {
	return g.grant.Authority.Resolve(ctx, selection)
}

// Recheck asks the caller too while the operation has a write to come. What was
// sent is recorded whether or not the caller may still send: a known start must
// stay known, and every further write asks the caller again as its parent. The
// turn it started reports events long after, and they need only the grant: there
// is nobody left to ask, and the write boundary refuses an operation that ended.
func (g granted) Recheck(ctx context.Context, binding task.Binding) error {
	if current := g.grant.Selection.Binding(); g.operation == "" && current.Same(binding) {
		binding = current // A read of a task from before the volume was renumbered.
	}
	if err := g.grant.Authority.Recheck(ctx, binding); err != nil {
		return err
	}
	if !g.profile.unsent(g.taskID, g.operation) {
		return nil
	}
	return g.profile.asked(ctx, g.operation)
}

func (g granted) RecheckParent(_ context.Context, parent task.Parent) error {
	if parent != (task.Parent{}) {
		return task.ErrIdentity
	}
	return nil
}

type participant struct {
	profile   *Service
	operation string
}

func (p participant) RecheckParent(ctx context.Context, _ task.Parent) error {
	return p.profile.asked(ctx, p.operation)
}

// unsent says the operation is the one the task is running and nothing of it has
// passed the write boundary yet.
func (s *Service) unsent(taskID, operation string) bool {
	s.d.Gate.Lock()
	defer s.d.Gate.Unlock()
	record := s.tasks[taskID]
	return operation != "" && record != nil && record.served != nil && record.served.operation == operation && !record.served.sent.Load()
}

// asked asks the caller of an operation. One that is no longer claimed has
// nobody to ask, and is refused.
func (s *Service) asked(ctx context.Context, operation string) error {
	if operation == "" {
		return nil
	}
	s.d.Gate.Lock()
	caller := s.callers[operation]
	s.d.Gate.Unlock()
	if caller == nil {
		return task.ErrUnavailable
	}
	return caller(ctx)
}

// Source is one turn's authority over a current selection. Each Task turn
// retains its own actual parent; only the immutable selection authority is
// shared across follow-up, so the original client's grant callback never needs
// rebinding. Parent IDs remain external lineage values.
type Source struct {
	selection clientport.ProfileAuthority
	profile   *Service
	original  task.Parent
	chat      peerport.ProfileChatBinding
	parent    peerport.ProfileParent
}

func (a *Source) selectParent(ctx context.Context, handle string) (*Source, error) {
	if a == nil || a.selection == nil || a.profile == nil {
		return nil, task.ErrUnavailable
	}
	if err := a.profile.available(ctx); err != nil {
		return nil, err
	}
	chat, err := a.profile.d.Chats(handle)
	if err != nil || (a.parent != nil && !sameChatTask(a.chat, chat.Binding)) {
		return nil, task.ErrIdentity
	}
	admitted, err := chat.Admission()
	if err != nil {
		return nil, task.ErrUnavailable
	}
	parent, err := admitted(a.original)
	if err != nil {
		return nil, err
	}
	next := *a
	next.chat, next.parent = chat.Binding, parent
	if err := next.RecheckParent(ctx, a.original); err != nil {
		return nil, err
	}
	return &next, nil
}

// Joined names what this turn's authority is made of. No production code calls
// it; tests, composition's included, are the only readers.
func (a *Source) Joined() (clientport.ProfileAuthority, peerport.ProfileParent) {
	return a.selection, a.parent
}

func (a *Source) Resolve(ctx context.Context, s task.Selection) (task.Binding, error) {
	return a.selection.Resolve(ctx, s)
}

func (a *Source) Recheck(ctx context.Context, b task.Binding) error {
	return a.selection.Recheck(ctx, b)
}

func (a *Source) RecheckParent(ctx context.Context, parent task.Parent) error {
	if a == nil || a.profile == nil || a.parent == nil {
		return task.ErrUnavailable
	}
	if err := a.profile.available(ctx); err != nil {
		return err
	}
	if err := a.parent.RecheckParent(ctx, parent); err != nil {
		return err
	}
	return a.profile.available(ctx)
}

// External Parent IDs are independent of Chat IDs. The actual initial Chat
// association is retained; an active unrelated Chat must not replace it. The
// existing Chat owner still decides whether this exact new turn is current.
func sameChatTask(old, next peerport.ProfileChatBinding) bool {
	if old.ProfileID != next.ProfileID || old.BackendGeneration != next.BackendGeneration || old.OwnerID != next.OwnerID || old.SessionID != next.SessionID || old.TaskID != next.TaskID || old.TaskEpoch != next.TaskEpoch || old.ParticipantID != next.ParticipantID || next.TurnGeneration < old.TurnGeneration {
		return false
	}
	return next.TurnGeneration > old.TurnGeneration || old == next
}

var _ peerport.Authority = (*Source)(nil)

// lateBudget is what the end of a lifetime gets that arrived after Retire.
const lateBudget = 9 * time.Second

// gate is a lock held by filling it.
type gate chan struct{}

func (g gate) lock()   { g <- struct{}{} }
func (g gate) unlock() { <-g }

// Lifetime is what the shared owner ends.
type Lifetime interface {
	comparable
	Close(context.Context) error
}

// Shared is the one Task lifetime of an engine run and the scratch it works in.
// The selected read and the handoff open each on first use and answer the same
// one to both, so the journal is opened once. The run ends it once, after the
// last handoff call.
type Shared[L Lifetime] struct {
	directory store.SelectedDirectory
	open      func() (L, error)
	timeout   func(context.Context, time.Duration) (context.Context, context.CancelFunc)

	// mu guards the rest.
	mu gate
	// opening is closed once lifetime and err hold the answer of the one
	// opening. Nothing is opened under mu: a filesystem that stalls must not
	// hold the end of the run.
	opening  chan struct{}
	lifetime L
	err      error
	ended    bool
	// abandoned says that Retire stopped waiting for the opening, so whoever
	// opens ends what arrives.
	abandoned bool
	// left is set when a lifetime did not end cleanly: a client of it may run on.
	// undrained is set when a call did not return: it may still use the scratch.
	left, undrained bool

	// scratching is closed once scratch and missing are answered.
	scratching chan struct{}
	scratch    store.SelectedScratch
	missing    error
}

// NewShared opens nothing. timeout is context.WithTimeout, injected because this
// layer may not reach it.
func NewShared[L Lifetime](directory store.SelectedDirectory, open func() (L, error), timeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)) *Shared[L] {
	return &Shared[L]{directory: directory, open: open, timeout: timeout, mu: make(gate, 1)}
}

// Open answers the lifetime, opening it on the first call. A failed opening is
// not tried again, and nothing opens after Retire. A lifetime answered beside an
// error is still retired.
func (s *Shared[L]) Open() (L, error) {
	s.mu.lock()
	opening, ended := s.opening, s.ended
	first := opening == nil && !ended
	if first {
		opening = make(chan struct{})
		s.opening = opening
	}
	s.mu.unlock()
	switch {
	case first:
		s.original(opening)
	case !ended:
		<-opening
	}
	s.mu.lock()
	defer s.mu.unlock()
	if s.ended {
		var none L
		return none, task.ErrUnavailable
	}
	return s.lifetime, s.err
}

// original is the one opening. One that Retire no longer waits for ends what it
// got: nobody else can.
func (s *Shared[L]) original(opening chan struct{}) {
	lifetime, err := s.open()
	s.mu.lock()
	s.lifetime, s.err = lifetime, err
	close(opening)
	abandoned := s.abandoned
	s.mu.unlock()
	var none L
	if abandoned && lifetime != none {
		ctx, cancel := s.timeout(context.Background(), lateBudget)
		defer cancel()
		_ = lifetime.Close(ctx) // Retire already told that it may run on.
	}
}

// Retire ends the lifetime that was opened, if one was, and then asks join
// whether every call that used it has returned. An opening that was not plainly
// refused, and an opening, an end or a join that outlasts ctx, leave the outcome
// unknown.
func (s *Shared[L]) Retire(ctx context.Context, join func(context.Context) bool) error {
	err := s.end(ctx)
	if !join(ctx) {
		s.mu.lock()
		s.undrained = true
		s.mu.unlock()
		err = errors.Join(task.ErrUnknown, err)
	}
	return err
}

// end takes no further opening and ends what the one opening made.
func (s *Shared[L]) end(ctx context.Context) error {
	s.mu.lock()
	s.ended = true
	opening := s.opening
	s.mu.unlock()
	if opening == nil {
		return nil
	}
	if !await(ctx, opening) {
		s.mu.lock()
		// The opener stores and closes under mu, so exactly one of both ends
		// what it got.
		if !closed(opening) {
			s.abandoned, s.left = true, true
			s.mu.unlock()
			return task.ErrUnknown
		}
		s.mu.unlock()
	}
	s.mu.lock()
	lifetime, failed := s.lifetime, s.err
	s.mu.unlock()
	var lost error
	if task.Unproved(failed) {
		lost = fmt.Errorf("%w: opening: %w", task.ErrUnknown, failed)
		s.mu.lock()
		s.left = true // What it left open was never closed.
		s.mu.unlock()
	}
	var none L
	if lifetime == none {
		return lost
	}
	// The end closes a journal, which takes no context.
	result := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		result <- lifetime.Close(ctx)
		close(done)
	}()
	err := task.ErrUnknown
	if await(ctx, done) {
		err = <-result
	}
	if err != nil {
		s.mu.lock()
		s.left = true
		s.mu.unlock()
	}
	if lost != nil {
		return errors.Join(lost, err)
	}
	return err
}

// await is true once done is closed. One already closed wins over an ended ctx.
func await(ctx context.Context, done <-chan struct{}) bool {
	if closed(done) {
		return true
	}
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return closed(done)
	}
}

func closed(done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	default:
		return false
	}
}

// Scratch is the directory of this run as one SelectedDirectory: it is opened
// once, for an original opening asks an empty directory and clients may be
// working in it by the next call.
func (s *Shared[L]) Scratch() store.SelectedDirectory { return scratch[L]{s} }

type scratch[L Lifetime] struct{ shared *Shared[L] }

func (d scratch[L]) Open(ctx context.Context) (store.SelectedScratch, error) {
	s := d.shared
	s.mu.lock()
	if s.ended {
		s.mu.unlock()
		return store.SelectedScratch{}, task.ErrUnavailable
	}
	scratching := s.scratching
	first := scratching == nil
	if first {
		scratching = make(chan struct{})
		s.scratching = scratching
	}
	s.mu.unlock()
	if first {
		// The directory outlives the call that happened to open it.
		root, err := s.directory.Open(context.WithoutCancel(ctx))
		s.mu.lock()
		s.scratch, s.missing = root, err
		close(scratching)
		s.mu.unlock()
	} else if !await(ctx, scratching) {
		return store.SelectedScratch{}, task.ErrUnavailable
	}
	s.mu.lock()
	defer s.mu.unlock()
	return s.scratch, s.missing
}

// Close releases the directory. Where Retire could not say that the clients all
// exited and the calls all returned, it does not, whatever the caller saw of its
// own.
func (d scratch[L]) Close(ctx context.Context, joins store.SelectedJoins) error {
	s := d.shared
	s.mu.lock()
	joins.OriginalClientExit = joins.OriginalClientExit && !s.left
	joins.ReadHandlersDrained = joins.ReadHandlersDrained && !s.undrained
	s.mu.unlock()
	return s.directory.Close(ctx, joins)
}

// admit takes the workflow's own copy of a plan over captured Tasks only.
func (w *Workflow) admit(plan wf.Plan) (wf.Plan, error) {
	copied, err := wf.Capture(plan)
	if err != nil {
		return wf.Plan{}, wf.ErrWorkflowInvalid
	}
	if copied.Parent != wf.Parent(w.parent) {
		return wf.Plan{}, wf.ErrWorkflowIdentity
	}
	for _, step := range copied.Steps {
		if w.turns[step.TaskID].owner == nil {
			return wf.Plan{}, wf.ErrWorkflowIdentity
		}
	}
	return copied, nil
}

func (s *Selector) publish(ctx context.Context, in capability.ProfileTurn, confirm func() error) (string, error) {
	d := s.profile.d
	chat, err := d.Chats(in.ChatHandle)
	if err != nil {
		return "", d.Classify(task.ErrIdentity)
	}
	id, err := s.d.Surface(ctx, in, confirm)
	if err != nil {
		return "", err
	}
	route := s.profile.route(in.Scope)
	if route == nil || s.profile.available(ctx) != nil {
		return "", d.Refuse("TASK_RUNTIME_OWNER_UNAVAILABLE")
	}
	s.d.Gate.Lock()
	defer s.d.Gate.Unlock()
	if len(s.turns) >= maxSelections || s.turns[id] != nil || s.profile.available(ctx) != nil {
		return "", d.Refuse("TASK_RUNTIME_UNAVAILABLE")
	}
	s.turns[id] = &selection{turn: in, chat: chat.Binding, route: route}
	return id, nil
}

// route finds the journal of one exactly selected turn, or nil. The gate covers
// the two map lookups only and nothing is copied.
func (s *Service) route(scope task.CurrentBinding) repo.SelectedJournal {
	s.d.Gate.Lock()
	defer s.d.Gate.Unlock()
	record := s.tasks[scope.TaskID]
	if record == nil {
		return nil
	}
	return record.turns[scope].route
}
