package connection

import "context"

// SupersedeCommand says that the owner took the connector over by hand.
type SupersedeCommand struct{}

// SupersedeResult is its answer.
type SupersedeResult struct{}

// Supersede keeps the launch's own resume from starting anything.
func (s *Service) Supersede(context.Context, SupersedeCommand) (*SupersedeResult, error) {
	s.deps.Resume.Supersede()
	return &SupersedeResult{}, nil
}
