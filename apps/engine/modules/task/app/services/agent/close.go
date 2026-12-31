package agent

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type CloseCommand struct{}

type CloseResult struct{}

// Close refuses every later call, ends the preparation under way and waits for
// it until ctx ends. Then what was begun may still run, which is task.ErrUnknown;
// a later Close waits for the same preparation again.
func (s *Service) Close(ctx context.Context, _ CloseCommand) (*CloseResult, error) {
	s.mu.lock()
	s.end()
	shared := s.flight
	s.mu.unlock()
	if shared != nil {
		select {
		case <-shared.done:
		case <-ctx.Done():
			select {
			case <-shared.done:
			default:
				return nil, task.ErrUnknown
			}
		}
	}
	return &CloseResult{}, nil
}
