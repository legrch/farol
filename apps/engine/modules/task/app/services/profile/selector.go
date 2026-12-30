package profile

import (
	"context"

	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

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
