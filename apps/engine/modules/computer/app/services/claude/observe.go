package claude

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
)

type ObserveQuery struct {
	Generation uint64
}

type ObserveResult struct {
	State claude.State
}

// Observe returns the current state on the first read, then waits for a change.
func (s *Service) Observe(ctx context.Context, q ObserveQuery) (*ObserveResult, error) {
	for {
		s.mu.Lock()
		state, changed := s.state, s.changed
		s.mu.Unlock()
		if state.Generation != q.Generation {
			return &ObserveResult{State: state}, nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}
