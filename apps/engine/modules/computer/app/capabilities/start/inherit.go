package start

import connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

// Inherit counts the starts of a lost connector that the cores before this one
// made with this core's own: the limit is one, whichever core made them. With
// successor the launch's own start takes the place of one of theirs. It is asked
// before the launch starts anything.
func (s *Capability) Inherit(restarts connector.Restarts, successor bool) {
	s.mu.lock()
	defer s.mu.unlock()
	s.supervision.Inherit(restarts, s.deps.Now())
	s.succeeds = successor
}
