package settings

import "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"

// Attach binds the serving authority, once, before any change is admitted. It is
// false where there is one already, or none to bind.
func (s *Capability) Attach(authority peer.DocumentAuthority) bool {
	s.turn.lock()
	defer s.turn.unlock()
	if s.authority != nil || authority == nil {
		return false
	}
	// mark reads it, also outside a turn.
	s.mu.lock()
	s.authority = authority
	s.mu.unlock()
	return true
}
