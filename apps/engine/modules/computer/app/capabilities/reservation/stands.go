package reservation

import "context"

// Stands reports that a hold is known to stand; an owner that cannot say proves
// none.
func (s *Capability) Stands(context.Context) bool {
	return s != nil && s.taken()
}
