package authority

import "context"

// ReleaseHoldCommand gives a hold of the asking connection back.
type ReleaseHoldCommand struct {
	ID         string
	Connection context.Context
}

// ReleaseHold ends the hold of that name, once.
func (s *Service) ReleaseHold(_ context.Context, cmd ReleaseHoldCommand) error {
	s.end(cmd.ID, cmd.Connection.Done())
	return nil
}
