package registry

import "context"

type DrainRegistryResult struct {
	Revision uint64
}

// DrainRegistry stops new admissions and edits for the rest of the process. The
// results of work already started are still taken. It answers once the running
// save has ended.
func (s *Service) DrainRegistry(context.Context) (*DrainRegistryResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if !s.opened {
		return nil, ErrUnavailable
	}
	s.draining = true
	return &DrainRegistryResult{Revision: s.state.Revision()}, nil
}
