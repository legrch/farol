package profile

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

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
