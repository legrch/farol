package reservation

import "context"

// Changing asks the current reservation each time settings are read, and whoever
// samples the reservation made at admission.
func (s *Capability) Changing() bool {
	return s.Held(context.Background())
}
