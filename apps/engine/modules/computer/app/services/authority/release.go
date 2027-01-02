package authority

import "context"

// ReleaseCommand gives a hold of the asking connection back.
type ReleaseCommand struct {
	ID         string
	Connection context.Context
}

// Release ends the hold of that name, once.
func (s *Service) Release(_ context.Context, cmd ReleaseCommand) error {
	s.end(cmd.ID, cmd.Connection.Done())
	return nil
}
