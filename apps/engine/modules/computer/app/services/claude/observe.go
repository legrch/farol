package claude

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
)

type ObserveClaudeQuery struct {
	Generation uint64
}

type ObserveClaudeResult struct {
	State claude.State
}

// ObserveClaude returns the current state on the first read, then waits for a change.
func (s *Service) ObserveClaude(ctx context.Context, q ObserveClaudeQuery) (*ObserveClaudeResult, error) {
	for {
		s.mu.Lock()
		state, changed := s.state, s.changed
		s.mu.Unlock()
		if state.Generation != q.Generation {
			return &ObserveClaudeResult{State: state}, nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}
