package discover

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type CloseCommand struct{}

type CloseResult struct{}

// Close begins no read any more, cancels those under way, given up or waited
// for, and waits for them until ctx ends. Then one may still run, which is
// task.ErrUnknown; a later Close waits for it again.
func (s *Service) Close(ctx context.Context, _ CloseCommand) (*CloseResult, error) {
	s.mu.lock()
	s.closed = true
	var running []*begun
	for r := range s.reads {
		r.cancel()
		running = append(running, r)
	}
	s.mu.unlock()
	for _, r := range running {
		select {
		case <-r.over:
		case <-ctx.Done():
			if !r.done() {
				return nil, task.ErrUnknown
			}
		}
	}
	return &CloseResult{}, nil
}
