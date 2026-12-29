package publication

import "context"

// InactiveQuery asks whether one fence revision is withdrawn and current.
type InactiveQuery struct {
	Fence uint64
}

// InactiveResult answers InactiveQuery.
type InactiveResult struct {
	Inactive bool
}

// Inactive reports whether fence is the exact current nonzero revision of
// an unexhausted, withdrawn fence: the only state a publication or an
// admission may start from.
func (s *Service) Inactive(_ context.Context, q InactiveQuery) (*InactiveResult, error) {
	s.fence.Lock()
	defer s.fence.Unlock()
	return &InactiveResult{Inactive: !s.active && !s.exhausted && q.Fence != 0 && s.revision == q.Fence}, nil
}
