package host

import "context"

// LeaveCommand ends one task or edit.
type LeaveCommand struct{ Operation string }

// LeaveResult is its answer.
type LeaveResult struct{}

// Leave ends an entry. An operation that is not entered is no error.
func (s *Service) Leave(_ context.Context, command LeaveCommand) (*LeaveResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	delete(s.entries, command.Operation)
	return &LeaveResult{}, nil
}
