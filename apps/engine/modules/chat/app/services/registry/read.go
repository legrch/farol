package registry

import "context"

type ReadRegistryResult struct {
	State
}

// ReadRegistry answers the whole committed state, also after a fence or a drain.
func (s *Service) ReadRegistry(context.Context) (*ReadRegistryResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if !s.opened {
		return nil, ErrUnavailable
	}
	return &ReadRegistryResult{view(s.state)}, nil
}
