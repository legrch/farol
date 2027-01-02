package registry

import "context"

type ReadQuery struct{}

type ReadResult struct {
	State
}

// Read answers the whole committed state, also after a fence or a drain.
func (s *Service) Read(context.Context, ReadQuery) (*ReadResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if !s.opened {
		return nil, ErrUnavailable
	}
	return &ReadResult{view(s.state)}, nil
}
