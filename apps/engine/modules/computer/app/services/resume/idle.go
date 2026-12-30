package resume

import "context"

// IdleQuery asks to wait for the runs queued so far.
type IdleQuery struct{}

// IdleResult says that they ended, or that the service closed.
type IdleResult struct{}

// Idle returns once every run queued before it has ended.
func (s *Service) Idle(ctx context.Context, _ IdleQuery) (*IdleResult, error) {
	s.mu.lock()
	turn := s.enqueue(func(uint64) Outcome { return skipped })
	s.mu.unlock()
	if _, err := await(ctx, turn); err != nil {
		return nil, err
	}
	return &IdleResult{}, nil
}
