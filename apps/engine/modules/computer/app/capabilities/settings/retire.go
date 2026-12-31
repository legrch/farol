package settings

import "context"

// Retire ends the writer's own work and the waiting of the desktop for the next
// state, for a runtime that retires or closes.
func (s *Capability) Retire() error {
	if err := s.StopOwnWork(context.Background()); err != nil {
		return err
	}
	s.Quiesce(context.Background())
	return nil
}
