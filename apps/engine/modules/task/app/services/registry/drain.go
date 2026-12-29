package registry

import "context"

type DrainCommand struct{}

type DrainResult struct{ Revision uint64 }

// Drain stops new admissions and edits for the rest of the process. The
// results of work already started are still taken. It answers once the running
// save has ended.
func (s *Service) Drain(ctx context.Context, _ DrainCommand) (*DrainResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if !s.opened {
		return nil, ErrUnavailable
	}
	s.draining = true
	s.stop()
	if err := s.flush(ctx); err != nil {
		return nil, err
	}
	return &DrainResult{Revision: s.view().Revision}, nil
}
