package settings

import (
	"context"

	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
)

// Attach binds the serving authority, once, before any change is admitted. It is
// false where there is one already, or none to bind.
func (s *Capability) Attach(authority peerport.DocumentAuthority) bool {
	defer s.enter(context.Background())()
	if s.authority != nil || authority == nil {
		return false
	}
	// mark reads it, also outside a turn.
	s.mu.Lock()
	s.authority = authority
	s.mu.Unlock()
	return true
}
