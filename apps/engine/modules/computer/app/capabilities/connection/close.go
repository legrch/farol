package connection

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Close ends every wait and check, closes what Farol does by itself and joins
// both. It stops no connector. Ending ctx ends the waiting, not the close.
func (s *Capability) Close(ctx context.Context) error {
	s.mu.Lock()
	s.closed, s.due = true, false
	s.withdraw(false)
	s.mu.Unlock()
	s.cancel()
	s.move()
	s.deps.Starts.Signal(context.WithoutCancel(ctx), capabilityport.ConnectionClosed)
	err := s.deps.Resume.Close(ctx)
	select {
	case <-s.ended:
	case <-ctx.Done():
		return ctx.Err()
	}
	return err
}
