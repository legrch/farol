package authority

import "context"

// ReleaseCommand gives a hold of the asking connection back.
type ReleaseCommand struct {
	ID         string
	Connection context.Context
}

// ReleaseResult says nothing: a hold that the connection does not have is no error.
// It was given back before, or was never its own.
type ReleaseResult struct{}

// Release ends the hold of that name, once.
func (s *Service) Release(_ context.Context, command ReleaseCommand) (*ReleaseResult, error) {
	s.end(command.ID, command.Connection.Done())
	return &ReleaseResult{}, nil
}
