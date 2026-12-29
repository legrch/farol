package registry

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

type OpenCommand struct{}

type OpenResult struct{ State }

// Open takes the ownership of the stored tasks and takes them into this run, the
// first and only step that may create anything. A turn the file holds as running
// is unknown now, and so is an Agent it holds as owing a result; that is saved
// before it is answered, and when it cannot be, the service does not open, and
// gives the ownership up. A refused Open may be tried again. A second Open
// answers the current state.
func (s *Service) Open(ctx context.Context, _ OpenCommand) (*OpenResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	switch {
	case s.opened:
		return &OpenResult{view(s.state)}, nil
	case s.fenced, s.closed:
		return nil, ErrUnavailable
	case s.parts.Repository == nil:
		return nil, ErrUnready
	}
	held, busy, err := s.parts.Repository.Own(ctx)
	if err != nil || busy {
		return nil, ErrUnready
	}
	s.held = held
	state, err := s.load(ctx)
	if err != nil {
		s.held = nil
		s.giveUp(held)
		return nil, err
	}
	s.state, s.opened = state, true
	s.whole = state.Revision() > 0 || len(state.Stored().Tasks) > 0
	// Only older builds wrote Agent inputs. A missing registry cannot prove
	// any of those tasks gone, even after this run starts saving new tasks.
	if s.whole && held.Sweep(ctx, state.Stored()) != nil {
		s.parts.Log.Println("task input cleanup failed")
	}
	return &OpenResult{view(state)}, nil
}

// load restores the owned file. What it returns is durably stored.
func (s *Service) load(ctx context.Context) (registry.Registry, error) {
	var state registry.Registry
	loaded, found, err := s.held.Load(ctx)
	// A stored identity that could only be answered as another one is as
	// unreadable as a broken file.
	if err != nil || !portable(loaded) {
		return state, ErrUnready
	}
	s.stored = nil
	if found {
		if state, err = state.Restore(loaded); err != nil {
			return state, ErrUnready
		}
		s.stored = &loaded
	}
	if restored := state.Stored(); !same(restored, loaded) {
		return state, s.write(ctx, restored, nil)
	}
	// What can be read may be what a failed directory sync left.
	if found && s.held.Confirm(ctx, loaded, nil) != nil {
		return state, ErrUnready
	}
	return state, nil
}

// giveUp ends an ownership. A failure here changes no answer.
func (s *Service) giveUp(held repo.Owned) {
	if err := held.Close(); err != nil {
		s.parts.Log.Println("live task ownership release failed")
	}
}
