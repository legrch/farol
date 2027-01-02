package registry

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

type OpenRegistryCommand struct {
	Cancellations []turn.Cancellation
}

type OpenRegistryResult struct {
	State
}

// OpenRegistry takes the ownership of the stored tasks and takes them into this run, the
// first and only step that may create anything. A running turn without a page
// result is unknown, and so is an Agent that owes a result. That is saved
// before it is answered, and when it cannot be, the service does not open, and
// gives the ownership up. A refused Open may be tried again. A second Open
// answers the current state.
func (s *Service) OpenRegistry(ctx context.Context, cmd OpenRegistryCommand) (*OpenRegistryResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	switch {
	case s.opened:
		return &OpenRegistryResult{view(s.state)}, nil
	case s.fenced, s.closed:
		return nil, ErrUnavailable
	case s.parts.Repository == nil:
		return nil, errUnready
	}
	ownResult, err := s.parts.Repository.OwnRegistry(ctx)
	if err != nil || ownResult.Busy {
		return nil, errUnready
	}
	held := ownResult.Owned
	s.held = held
	state, err := s.load(ctx, cmd.Cancellations)
	if err != nil {
		s.held = nil
		s.giveUp(held)
		return nil, err
	}
	s.state, s.opened = state, true
	s.whole = state.Revision() > 0 || len(state.Stored().Tasks) > 0
	return &OpenRegistryResult{view(state)}, nil
}

// load restores the owned file. What it returns is durably stored.
func (s *Service) load(ctx context.Context, results []turn.Cancellation) (conversation.Registry, error) {
	var state conversation.Registry
	stored, err := s.held.FindRegistry(ctx)
	var loaded conversation.Stored
	if stored != nil {
		loaded = *stored
	}
	// A stored identity that could only be answered as another one is as
	// unreadable as a broken file.
	if err != nil || !portable(loaded) {
		return state, errUnready
	}
	s.stored = nil
	if stored != nil {
		if state, err = state.Rehydrate(loaded, results...); err != nil {
			return state, errUnready
		}
		s.stored = &loaded
	}
	if restored := state.Stored(); !same(restored, loaded) {
		return state, s.write(ctx, restored, nil)
	}
	// What can be read may be what a failed directory sync left.
	if stored != nil && s.held.ConfirmRegistry(ctx, repoport.ConfirmRegistryParams{
		Next:     loaded,
		Previous: nil,
	}) != nil {
		return state, errUnready
	}
	return state, nil
}

// giveUp ends an ownership. A failure here changes no answer.
func (s *Service) giveUp(held repoport.Owned) {
	if err := held.Close(); err != nil {
		s.parts.Log.Println("live task ownership release failed")
	}
}
