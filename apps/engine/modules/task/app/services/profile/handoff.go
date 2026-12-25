package profile

import (
	"context"
	"errors"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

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
	sent bool
	// grant is the latest read of the live publication: a publication can move
	// on while its selection stays equal.
	grant *capability.HandoffGrant
	// spent is the latest epoch of a turn that was forgotten.
	spent uint64
	// ended is the last turn whose end a closed client was told. The journal may
	// lack that report, and Codex may list the turn as running for a while.
	ended task.Reference
}

// observer is the client that may only read.
type observer struct {
	client    clientport.ProfileClient
	selection clientport.ProfileSelection
	grant     *capability.HandoffGrant
}

func NewHandoff(s *Service, build capability.HandoffBuild) (*Handoff, error) {
	if s == nil || build == nil {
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
	if err := s.serves(ctx, in); err != nil {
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
	if effect.Action == task.Cancel && reused && kept == nothing {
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
	if kept != settled || receipt.Code == task.NotSent || effect.Action == task.Cancel && receipt.State == task.Rejected {
		s.drop(ctx, record)
	}
	s.leave(record, in.Turn, kept == nothing && (effect.Action == task.Create || effect.Action == task.Continue), fresh && effect.Action == task.Create)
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
	s.d.Gate.Lock()
	if s.d.Closed.Load() {
		s.d.Gate.Unlock()
		return task.Receipt{}, false, task.ErrUnavailable
	}
	if reused = record.client != nil; !reused {
		client, err := s.open(ctx, in.Grant.Selection, func() *capability.HandoffGrant { return record.served.grant }, s.recheckDispatch, in.Turn.TaskID)
		if err != nil {
			s.d.Gate.Unlock()
			return task.Receipt{}, false, err
		}
		record.client, record.selection = client, in.Grant.Selection
	}
	client, selected := record.client, record.turns[in.Turn]
	s.d.Gate.Unlock()
	turn, err := h.build(selected.route, client, selected.authority, true)
	if err != nil {
		return task.Receipt{}, reused, err
	}
	receipt, err = turn.Apply(ctx, effect)
	return receipt, reused, err
}

func (h *Handoff) Read(ctx context.Context, in capability.HandoffScope, read func(context.Context, capability.HandoffTurn, repo.SelectedJournal) error) error {
	s := h.profile
	if err := s.serves(ctx, in); err != nil {
		return err
	}
	reused, err := h.observe(ctx, in, read)
	if reused && errors.Is(err, task.ErrUnknown) && ctx.Err() == nil {
		// The client may have lost its connection long before this call.
		_, err = h.observe(ctx, in, read)
	}
	return err
}

// observe runs read once. Reused says that the client was there before.
func (h *Handoff) observe(ctx context.Context, in capability.HandoffScope, read func(context.Context, capability.HandoffTurn, repo.SelectedJournal) error) (reused bool, err error) {
	s := h.profile
	// What is opened here is closed also when the call is gone.
	lasting := context.WithoutCancel(ctx)
	s.d.Gate.Lock()
	record, _, err := s.serve(in)
	if err != nil {
		s.d.Gate.Unlock()
		return false, err
	}
	route := record.turns[in.Turn].route
	var stale clientport.ProfileClient
	if s.observer.client != nil && s.observer.selection != in.Grant.Selection {
		stale, s.observer = s.observer.client, observer{}
	}
	s.observer.grant = in.Grant
	if reused = s.observer.client != nil; !reused {
		s.observer.client, err = s.open(lasting, in.Grant.Selection, func() *capability.HandoffGrant { return s.observer.grant }, func(context.Context, task.Intent) error {
			return task.ErrUnsupported // Permanently read-only; no Task dispatch authority.
		}, handoffRead)
		s.observer.selection = in.Grant.Selection
	}
	client := s.observer.client
	s.d.Gate.Unlock()
	// A reading client has nothing in flight that its end could leave unknown.
	// One that does not close stays registered for Close to report.
	_ = s.release(lasting, stale)
	if err != nil {
		return false, err
	}
	turn, err := h.build(route, client, s.asking(in.Grant, in.Turn.TaskID, ""), false)
	if err == nil {
		err = read(ctx, turn, route)
	}
	if errors.Is(err, task.ErrUnknown) {
		// Its connection may be the reason, and a client connects only once.
		s.d.Gate.Lock()
		if s.observer.client == client {
			s.observer = observer{}
		}
		s.d.Gate.Unlock()
		_ = s.release(lasting, client)
	}
	return reused, err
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

// serves refuses a scope that is not this lifetime's own.
func (s *Service) serves(ctx context.Context, in capability.HandoffScope) error {
	if err := s.available(ctx); err != nil {
		return err
	}
	b, g := in.Turn, in.Grant
	admission := task.AdmissionBinding{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID}
	if g == nil || !admission.Valid() || s.d.Missing(g.Selection) || s.d.Missing(g.Authority) {
		return task.ErrInvalid
	}
	binding := g.Selection.Binding()
	if !s.own(g.Origin) || b.OwnerID != s.d.OwnerID || !binding.Valid() || binding.Provider != task.Codex || binding.ProfileID != s.d.ProfileID || !s.d.Bound() {
		return task.ErrIdentity
	}
	if !g.See || s.d.Clients == nil || s.d.Journal == nil || s.d.Journal.Unreadable() {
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
	record.served.operation, record.served.grant, record.served.sent = operation, in.Grant, false
	selected := record.turns[in.Turn]
	selected.authority = s.asking(in.Grant, in.Turn.TaskID, operation)
	record.turns[in.Turn] = selected
	return record, fresh, nil
}

// kept is what the journal has of an effect.
type kept uint8

const (
	unsettled kept = iota
	settled
	nothing
)

// outcome tells what became of an effect. Only the journal can say that nothing
// did: an error of the way there is a refusal when it has no such operation.
func (s *Service) outcome(ctx context.Context, operation string, receipt task.Receipt, err error) (task.Receipt, kept, error) {
	if err == nil && receipt.State == task.Known {
		return receipt, settled, nil
	}
	op, lookup := s.d.Journal.Lookup(ctx, operation)
	switch {
	case lookup != nil || op == nil && err == nil:
		return task.Receipt{}, unsettled, task.ErrUnknown
	case op == nil:
		if errors.Is(err, task.ErrUnknown) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			err = task.ErrUnavailable
		}
		return task.Receipt{}, nothing, err
	case !op.Settled:
		return task.Receipt{State: task.Uncertain}, unsettled, nil
	}
	return op.Receipt, settled, nil
}

// leave ends an effect. A turn that never began is forgotten, for its route
// serves nothing more. Its task goes with it only when that was never created:
// one the journal has may be read right now over a route of the same owner.
func (s *Service) leave(record *owned, scope task.CurrentBinding, unbegun, uncreated bool) {
	s.d.Gate.Lock()
	defer s.d.Gate.Unlock()
	record.served.operation, record.served.sent = "", false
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
	client := record.client
	record.client = nil
	s.d.Gate.Unlock()
	s.part(ctx, record, client)
}

// part closes a client its task has given up, and keeps what it was told of an end.
func (s *Service) part(ctx context.Context, record *owned, client clientport.ProfileClient) {
	_ = s.release(ctx, client)
	if at := ended(client); at != (task.Reference{}) {
		s.d.Gate.Lock()
		record.served.ended = at
		s.d.Gate.Unlock()
	}
}

// ended is zero for a client that is told of no end.
func ended(client clientport.ProfileClient) task.Reference {
	if witness, ok := client.(clientport.EndWitness); ok {
		return witness.Ended()
	}
	return task.Reference{}
}

// over says that a client of the task, this one or one before, was told that
// exactly this turn ended.
func (s *Service) over(record *owned, turn task.Reference) bool {
	s.d.Gate.Lock()
	client, before := record.client, record.served.ended
	s.d.Gate.Unlock()
	return turn != (task.Reference{}) && (before == turn || ended(client) == turn)
}

// retire closes, before an effect, this task's client when the grant was renewed
// since, and the idle ones of other tasks. A client with an effect in flight
// stays. One that does not close holds nothing back: only an effect in flight
// passes the write boundary.
func (s *Service) retire(ctx context.Context, in capability.HandoffScope, record *owned) {
	s.d.Gate.Lock()
	idle := map[*owned]clientport.ProfileClient{}
	for _, other := range s.tasks {
		if other.client == nil || other.served == nil {
			continue
		}
		if other == record && record.selection != in.Grant.Selection || other != record && other.served.operation == "" {
			idle[other] = other.client
			other.client = nil
		}
	}
	s.d.Gate.Unlock()
	for other, client := range idle {
		s.part(ctx, other, client)
	}
}

// release closes a client outside the gate. One that fails to close stays
// registered, for Close to try again and report.
func (s *Service) release(ctx context.Context, client clientport.ProfileClient) error {
	if client == nil {
		return nil
	}
	if err := client.Close(ctx); err != nil {
		return err
	}
	s.d.Gate.Lock()
	defer s.d.Gate.Unlock()
	delete(s.clients, client)
	return nil
}

// open constructs and registers an inert client under the gate, so Close cannot
// miss it. Its grant is read when asked, not when opened.
func (s *Service) open(ctx context.Context, selection clientport.ProfileSelection, granted func() *capability.HandoffGrant, dispatch func(context.Context, task.Intent) error, purpose string) (clientport.ProfileClient, error) {
	client, err := s.d.Clients.Open(selection, func(ctx context.Context, binding task.Binding) error {
		s.d.Gate.Lock()
		grant := granted()
		s.d.Gate.Unlock()
		if grant == nil {
			return task.ErrUnavailable
		}
		return s.asking(grant, "", "").Recheck(ctx, binding)
	}, dispatch)
	if client != nil && s.clients[client] != "" {
		return nil, task.ErrUnavailable
	}
	if err != nil || client == nil {
		if client != nil {
			// It was never connected, so closing it waits for nothing.
			if failure := client.Close(ctx); failure != nil {
				s.unclosed = append(s.unclosed, failure)
			}
		}
		return nil, task.ErrUnavailable
	}
	s.clients[client] = purpose
	return client, nil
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

var _ peer.Authority = granted{}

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
	return operation != "" && record != nil && record.served != nil && record.served.operation == operation && !record.served.sent
}

// passed marks that a write of the operation a task is running has passed its
// last check.
func (s *Service) passed(record *owned, operation string) {
	s.d.Gate.Lock()
	defer s.d.Gate.Unlock()
	if record.served != nil && record.served.operation == operation {
		record.served.sent = true
	}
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
