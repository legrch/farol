package settings

import "context"

// Quiesce ends every wait, for a retiring runtime: it releases the waiting calls,
// and later ones answer at once.
func (s *Capability) Quiesce(context.Context) {
	s.deps.Claude.Retire()
	s.mu.Lock()
	s.quiet = true
	s.mark()
	s.mu.Unlock()
}
