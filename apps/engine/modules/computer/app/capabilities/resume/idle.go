package resume

import "context"

// Idle returns once every run queued before it has ended.
func (s *Capability) Idle(ctx context.Context) error {
	s.mu.lock()
	turn := s.enqueue(func(uint64) outcome { return skipped })
	s.mu.unlock()
	if _, err := await(ctx, turn); err != nil {
		return err
	}
	return nil
}
