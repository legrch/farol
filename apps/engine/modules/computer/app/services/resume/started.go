package resume

import "context"

// StartedCommand says that a start of the owner's own was answered other than
// refused: it made a connection, or may have.
type StartedCommand struct{}

// StartedResult is its answer.
type StartedResult struct{}

// Started ends the hold of an owner's Stop that was not saved, and what is known
// of the connector before it. A Stop of the owner since that start ends ctx
// before it says Stopped, and then its word stands. An update's does not end it.
func (s *Service) Started(ctx context.Context, _ StartedCommand) (*StartedResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	if ctx.Err() == nil {
		s.unsaved, s.endedBy = false, 0
	}
	return &StartedResult{}, nil
}
