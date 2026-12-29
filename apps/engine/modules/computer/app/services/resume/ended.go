package resume

import "context"

// EndedCommand says that a stop for a change of the folders was confirmed. Live:
// it ended a connector that nobody had stopped.
type EndedCommand struct{ Live bool }

// EndedResult is its answer.
type EndedResult struct{}

// Ended lets one start of the folder flow give the connector back, also one that
// this owner still meant to give back itself. Over a Stop of the owner it changes
// nothing.
func (s *Service) Ended(_ context.Context, command EndedCommand) (*EndedResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	if s.endedBy != byOwner && (command.Live || s.intends()) {
		s.endedBy = byChange
	}
	return &EndedResult{}, nil
}
