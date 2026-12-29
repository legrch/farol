package publication

import "context"

// ActiveQuery asks whether one fence revision is active.
type ActiveQuery struct {
	Fence uint64
}

// ActiveResult answers ActiveQuery.
type ActiveResult struct {
	Active bool
}

// Active reports whether fence is the active revision of an unexhausted
// fence.
func (s *Service) Active(_ context.Context, q ActiveQuery) (*ActiveResult, error) {
	s.fence.Lock()
	defer s.fence.Unlock()
	return &ActiveResult{Active: s.current(q.Fence)}, nil
}
