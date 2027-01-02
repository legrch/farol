package start

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Inherit counts the starts of a lost connector that the cores before this one
// made with this core's own: the limit is one, whichever core made them. With
// successor the launch's own start takes the place of one of theirs. It is asked
// before the launch starts anything.
func (s *Capability) Inherit(params capabilityport.InheritParams) {
	restarts := params.Restarts
	successor := params.Successor

	s.mu.Lock()
	defer s.mu.Unlock()
	s.supervision.Inherit(restarts, s.deps.Now())
	s.succeeds = successor
}
