package settings

import "context"

// Withheld is what the owner shows of a change that is not known as saved. What
// it cannot show serves nothing either.
func (s *Capability) Withheld(ctx context.Context) bool {
	return s.Snapshot(ctx).Withheld
}
