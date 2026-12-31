package resume

import "context"

// Started ends the hold of an owner's Stop that was not saved, and what is known
// of the connector before it. A Stop of the owner since that start ends ctx
// before it says Stopped, and then its word stands.
func (s *Capability) Started(ctx context.Context) {
	s.mu.lock()
	defer s.mu.unlock()
	if ctx.Err() == nil {
		s.unsaved, s.endedBy = false, 0
	}
}
