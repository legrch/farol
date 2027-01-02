package reservation

import "context"

// HoldSettled takes the reservation and the connector's slot, as a change of
// the key does, and answers no document. Nil where a change, a start, an
// unfinished original stop, a Quit holds them.
func (s *Capability) HoldSettled(ctx context.Context) func() {
	return s.ReserveKeyChange(ctx).Release
}
