package registry

import (
	"context"

	"github.com/legrch/farol/modules/task/domain/registry"
)

type OpenCommand struct{}

type OpenResult struct{ State }

// Open takes the stored tasks into this run, the first and only step that may
// create anything. A turn the file holds as running is unknown now, and that is
// saved before it is answered; when it cannot be, the service does not open. A
// second Open answers the current state.
func (s *Service) Open(ctx context.Context, _ OpenCommand) (*OpenResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	switch {
	case s.opened:
		return &OpenResult{view(s.state)}, nil
	case s.fenced:
		return nil, ErrUnavailable
	case s.parts.Repository == nil:
		return nil, ErrUnready
	}
	loaded, found, err := s.parts.Repository.Load(ctx)
	if err != nil {
		return nil, ErrUnready
	}
	var state registry.Registry
	s.stored = nil
	if found {
		if state, err = state.Restore(loaded); err != nil {
			return nil, ErrUnready
		}
		s.stored = &loaded
	}
	if restored := state.Stored(); !same(restored, loaded) {
		if err := s.write(ctx, restored, nil); err != nil {
			return nil, err
		}
	}
	s.state, s.opened = state, true
	return &OpenResult{view(state)}, nil
}
