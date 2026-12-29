package resume

import "context"

// SupersedeCommand says that the owner started, repaired or saved and connected
// the connector by hand.
type SupersedeCommand struct{}

// SupersedeResult is its answer.
type SupersedeResult struct{}

// Supersede leaves the connector to the owner: the launch resume starts
// nothing.
func (s *Service) Supersede(context.Context, SupersedeCommand) (*SupersedeResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	s.superseded = true
	return &SupersedeResult{}, nil
}
