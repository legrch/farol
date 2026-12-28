package profile

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

const maxSelections = 4096

// SelectorDependencies are what a Selector needs beyond its lifetime.
type SelectorDependencies struct {
	Surface capability.ProfileSurface
	Gate    client.ProfileGate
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
	chat      peer.ProfileChatBinding
	route     repo.SelectedJournal
	selecting bool
	advanced  bool
	// provisional marks a follow-up's address that was not returned to anyone,
	// for good when the follow-up failed. The entry itself stays, so a later
	// Continue or cleanup meets it as before; only observation leaves it out.
	provisional bool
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

// BeginCommand comes from trusted current host and settings composition. It
// carries no caller-selected coding Task identity or epoch.
type BeginCommand struct {
	Selection  client.ProfileSelection
	Authority  peer.Authority
	Delivery   peer.Delivery
	ChatHandle string
	Parent     task.Parent
}

type BeginResult struct{ HandleID string }

// Begin creates independent coding identities. Chat's task epoch, turn
// generation and caller-supplied IDs are not an admission authority source.
// It opens no provider connection and publishes no durable Task intention.
func (s *Selector) Begin(ctx context.Context, c BeginCommand) (*BeginResult, error) {
	if err := s.Ready(ctx); err != nil {
		return nil, err
	}
	d := s.profile.d
	if d.Missing(c.Authority) {
		return nil, d.Refuse("TASK_RUNTIME_AUTHORITY_UNAVAILABLE")
	}
	if d.Missing(c.Selection) {
		return nil, d.Refuse("TASK_RUNTIME_INPUT_INVALID")
	}
	if err := c.Authority.Recheck(ctx, c.Selection.Binding()); err != nil {
		return nil, d.Classify(err)
	}
	var ids [4]string
	for n := range ids {
		id, err := s.d.NewID()
		if err != nil {
			return nil, d.Refuse("TASK_RUNTIME_UNAVAILABLE")
		}
		ids[n] = id
	}
	id, _, err := s.publish(ctx, capability.ProfileTurn{
		Scope:     task.CurrentBinding{OwnerID: d.OwnerID, SessionID: ids[0], TaskID: ids[1], TaskEpoch: 1, ParticipantID: ids[2], TurnID: ids[3]},
		Selection: c.Selection, Authority: c.Authority, Delivery: c.Delivery, ChatHandle: c.ChatHandle, Parent: c.Parent,
	}, false)
	if err != nil {
		return nil, err
	}
	return &BeginResult{HandleID: id}, nil
}

// CurrentCommand joins a current selection to its initiating Chat turn.
// Authority is constructed only after the lifetime accepted the selection.
type CurrentCommand struct {
	Authority  func() (client.ProfileAuthority, error)
	Selection  client.ProfileSelection
	Delivery   peer.Delivery
	ChatHandle string
	Parent     task.Parent
}

// Current joins Task's immutable selection authority to the actual retained
// Chat parent and begins over the existing selector, owner and lazy client.
func (s *Selector) Current(ctx context.Context, c CurrentCommand) (*BeginResult, error) {
	if err := s.Ready(ctx); err != nil {
		return nil, err
	}
	selected, err := c.Authority()
	if err != nil {
		return nil, s.profile.d.Classify(err)
	}
	source := &Source{selection: selected, profile: s.profile, original: c.Parent}
	source, err = source.selectParent(ctx, c.ChatHandle)
	if err != nil {
		return nil, s.profile.d.Classify(err)
	}
	return s.Begin(ctx, BeginCommand{Selection: c.Selection, Authority: source, Delivery: c.Delivery, ChatHandle: c.ChatHandle, Parent: c.Parent})
}

// PublishedCommand joins a live publication to its initiating Chat turn. Origin
// is that of the publication: composition reads it from the publication, never
// from a request, and only this lifetime's own is selected over.
type PublishedCommand struct {
	Origin     codex.ProfileOrigin
	Source     client.ProfilePublication
	Delivery   peer.Delivery
	ChatHandle string
	Parent     task.Parent
}

// Published begins over the current selection of a publication. It introduces no
// engine, reverse RPC or disk cache.
func (s *Selector) Published(ctx context.Context, c PublishedCommand) (*BeginResult, error) {
	if err := s.Ready(ctx); err != nil {
		return nil, err
	}
	if !s.profile.own(c.Origin) {
		return nil, s.profile.d.Classify(task.ErrIdentity)
	}
	selected, authority, err := c.Source.Follow(ctx, s.profile.available)
	if err != nil {
		return nil, s.profile.d.Classify(err)
	}
	return s.Current(ctx, CurrentCommand{Authority: authority, Selection: selected, Delivery: c.Delivery, ChatHandle: c.ChatHandle, Parent: c.Parent})
}

func (s *Selector) publish(ctx context.Context, in capability.ProfileTurn, provisional bool) (string, *selection, error) {
	d := s.profile.d
	chat, err := d.Chats(in.ChatHandle)
	if err != nil {
		return "", nil, d.Classify(task.ErrIdentity)
	}
	id, err := s.d.Surface(ctx, in)
	if err != nil {
		return "", nil, err
	}
	route := s.profile.route(in.Scope)
	if route == nil || s.profile.available(ctx) != nil {
		return "", nil, d.Refuse("TASK_RUNTIME_OWNER_UNAVAILABLE")
	}
	s.d.Gate.Lock()
	defer s.d.Gate.Unlock()
	if len(s.turns) >= maxSelections || s.turns[id] != nil || s.profile.available(ctx) != nil {
		return "", nil, d.Refuse("TASK_RUNTIME_UNAVAILABLE")
	}
	record := &selection{turn: in, chat: chat.Binding, route: route, provisional: provisional}
	s.turns[id] = record
	return id, record, nil
}

type ContinueCommand struct{ HandleID, DispatchID, ChatHandle string }

type ContinueResult struct{ HandleID string }

// Continue selects a fresh scope for a known completed exact dispatch. This
// first startup path intentionally selects only completed tasks. The Task
// service remains responsible for capability, parent and journal-CAS admission
// at the later Continue call. Selection itself is no grant or reservation.
func (s *Selector) Continue(ctx context.Context, c ContinueCommand) (*ContinueResult, error) {
	if err := s.Ready(ctx); err != nil {
		return nil, err
	}
	d := s.profile.d
	if !s.d.ValidID(c.HandleID) || !task.ID(c.DispatchID) || !s.d.ValidID(c.ChatHandle) {
		return nil, d.Classify(task.ErrInvalid)
	}
	s.d.Gate.Lock()
	record := s.turns[c.HandleID]
	if record == nil || record.selecting || record.advanced {
		s.d.Gate.Unlock()
		return nil, d.Classify(task.ErrState)
	}
	record.selecting = true
	s.d.Gate.Unlock()
	defer func() { s.d.Gate.Lock(); record.selecting = false; s.d.Gate.Unlock() }()
	input := record.turn
	chat, err := d.Chats(c.ChatHandle)
	if err != nil || !sameChatTask(record.chat, chat.Binding) {
		return nil, d.Classify(task.ErrIdentity)
	}
	if input.Scope.TaskEpoch == ^uint64(0) {
		return nil, d.Classify(task.ErrState)
	}
	if !input.Selection.Follows() {
		return nil, d.Classify(task.ErrUnsupported)
	}
	if err := input.Authority.Recheck(ctx, input.Selection.Binding()); err != nil {
		return nil, d.Classify(err)
	}
	// Damage already known is refused as Select refuses it, after the last wait
	// before the first read. Damage first met later leaves the outcome unknown.
	if d.Journal != nil && d.Journal.Unreadable() {
		return nil, d.Refuse("TASK_RUNTIME_UNAVAILABLE")
	}
	before, err := record.completed(ctx, c.DispatchID)
	if err != nil {
		return nil, d.Classify(err)
	}
	id, err := s.d.NewID()
	if err != nil {
		return nil, d.Refuse("TASK_RUNTIME_UNAVAILABLE")
	}
	input.Scope.TaskEpoch++
	input.Scope.TurnID, input.ChatHandle = id, c.ChatHandle
	if source, ok := input.Authority.(*Source); ok {
		// Rebind only the actual parent for this same-Chat turn. The selected
		// host/grant reader and original lazy provider client remain fixed.
		input.Authority, err = source.selectParent(ctx, c.ChatHandle)
		if err != nil {
			return nil, d.Classify(err)
		}
	}
	next, followed, err := s.publish(ctx, input, true)
	if err != nil {
		return nil, err
	}
	// Parent selection can wait. Do not expose the new scope after a concurrent
	// journal change; an unreturned address stays provisional and is retained
	// only for bounded cleanup.
	after, err := record.completed(ctx, c.DispatchID)
	if err != nil || *after != *before || s.Ready(ctx) != nil {
		return nil, d.Classify(task.ErrUnknown)
	}
	s.d.Gate.Lock()
	record.advanced, followed.provisional = true, false
	s.d.Gate.Unlock()
	return &ContinueResult{HandleID: next}, nil
}

func (r *selection) completed(ctx context.Context, dispatchID string) (*repo.Snapshot, error) {
	state, err := r.route.Read(ctx, r.turn.Scope.TaskID)
	if err != nil {
		return nil, err
	}
	if state == nil {
		return nil, task.ErrNotFound
	}
	if state.Pending != "" {
		return nil, task.ErrUnknown
	}
	b := r.turn.Scope
	expected := task.AdmissionBinding{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID}
	v := state.Task
	if v.ID != b.TaskID || v.Binding != r.turn.Selection.Binding() || v.Parent != r.turn.Parent || v.DispatchID != dispatchID || v.Admission.Binding != expected {
		return nil, task.ErrIdentity
	}
	if v.Lifecycle != task.Completed || v.Admission.State != task.AdmissionClosed || !v.Reference.Complete(task.Codex) {
		return nil, task.ErrState
	}
	return state, nil
}

// TurnsQuery, TurnsResult and RetainedSelection serve Turns, which no
// production code calls; tests, composition's included, are the only readers.
type TurnsQuery struct{}

type TurnsResult struct{ Turns map[string]RetainedSelection }

// RetainedSelection is what one issued address was selected over.
type RetainedSelection struct {
	Turn  capability.ProfileTurn
	Route repo.SelectedJournal
}

// Turns is observation only; it neither selects nor advances, and it leaves out
// provisional addresses. No production code calls it; tests, composition's
// included, are the only readers.
func (s *Selector) Turns(_ context.Context, _ TurnsQuery) (*TurnsResult, error) {
	s.d.Gate.Lock()
	defer s.d.Gate.Unlock()
	out := make(map[string]RetainedSelection, len(s.turns))
	for id, record := range s.turns {
		if record.provisional {
			continue
		}
		out[id] = RetainedSelection{Turn: record.turn, Route: record.route}
	}
	return &TurnsResult{Turns: out}, nil
}
