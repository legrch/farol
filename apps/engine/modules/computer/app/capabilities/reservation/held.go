package reservation

import "context"

// Held reports that somebody holds it now; an owner that cannot say is held.
func (s *Capability) Held(context.Context) bool {
	return s == nil || s.taken()
}
