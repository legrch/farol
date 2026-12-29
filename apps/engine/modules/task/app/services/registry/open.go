package registry

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

type OpenCommand struct{ Pages []registry.Page }

type OpenResult struct{ State }

// Open takes the ownership of the stored tasks and takes them into this run, the
// first and only step that may create anything. A turn the file holds as running
// is unknown now, and so is an Agent it holds as owing a result; that is saved
// before it is answered, and when it cannot be, the service does not open, and
// gives the ownership up. A refused Open may be tried again. A second Open
// flushes known debt and answers the current state without replaying pages.
func (s *Service) Open(ctx context.Context, cmd OpenCommand) (*OpenResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	switch {
	case s.opened:
		if !s.draining && !s.fenced {
			if err := s.flush(ctx); err == ErrUnconfirmed {
				return nil, err
			}
		}
		return &OpenResult{s.view()}, nil
	case s.fenced, s.closed:
		return nil, ErrUnavailable
	case s.parts.Repository == nil:
		return nil, ErrUnready
	}
	seen := map[string]bool{}
	for _, page := range cmd.Pages {
		if !page.Valid() || seen[page.ID] {
			return nil, registry.ErrValue
		}
		seen[page.ID] = true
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
	for _, page := range cmd.Pages {
		task := registry.Ticket{TaskID: page.ID, TurnID: page.TurnID}
		for _, fact := range page.Reports(state) {
			if _, err := s.report(ctx, task, fact); err != nil {
				return nil, err
			}
		}
	}
	return &OpenResult{s.view()}, nil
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
