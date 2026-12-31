package settings

import "context"

// Owed publishes an approval that a write left unpublished, where it may, and
// reports whether one still is.
func (s *Capability) Owed(ctx context.Context) bool {
	return s.Restore(ctx).Owed
}
