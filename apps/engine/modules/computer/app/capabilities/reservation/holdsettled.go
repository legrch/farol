package reservation

import "context"

// HoldSettled takes the reservation and the connector's slot, as a change of
// the key does, and answers no document. False where a change, a start, an
// unfinished original stop, a Quit holds them.
func (s *Capability) HoldSettled(ctx context.Context) (func(), bool) {
	release, _ := s.ReserveKeyChange(ctx)
	return release, release != nil
}
