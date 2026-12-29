package selection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type ShutCommand struct{}

type ShutResult struct{}

// Shut takes no read any more, waits for an opening already under way and
// releases nothing. The run shuts the read before it ends a lifetime the read
// shares: an opening that met an ended lifetime would keep that failure, and its
// cleanup could never call the read joined. An opening that outlasts the wait,
// which the caller's context neither shortens nor renews, is unknown. A nil
// Service has nothing to shut.
func (s *Service) Shut(context.Context, ShutCommand) (*ShutResult, error) {
	if s == nil {
		return &ShutResult{}, nil
	}
	s.gate.Lock()
	s.shut = true
	opening := s.initDone
	s.gate.Unlock()
	if opening == nil {
		return &ShutResult{}, nil
	}
	ctx, cancel := s.timeout(context.Background(), cleanupBudget)
	defer cancel()
	select {
	case <-opening:
		return &ShutResult{}, nil
	case <-ctx.Done():
		return nil, task.ErrUnknown
	}
}
