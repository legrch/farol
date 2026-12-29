package connection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// CloseCommand ends the service.
type CloseCommand struct{}

// CloseResult says that nothing of it is left running.
type CloseResult struct{}

// Close ends every wait and check, closes what Farol does by itself and joins
// both. It stops no connector. Ending ctx ends the waiting, not the close.
func (s *Service) Close(ctx context.Context, _ CloseCommand) (*CloseResult, error) {
	s.mu.lock()
	s.closed, s.due = true, false
	s.withdraw(false)
	s.mu.unlock()
	s.cancel()
	s.move()
	s.deps.Starts.Signal(context.WithoutCancel(ctx), capability.ConnectionClosed)
	err := s.deps.Resume.Close(ctx)
	select {
	case <-s.ended:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	return &CloseResult{}, nil
}
