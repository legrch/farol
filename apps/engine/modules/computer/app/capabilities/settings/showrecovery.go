package settings

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// ShowRecovery receives a fresh copy from custody. Only a change visible over
// the current fence wakes readers. The saved document keeps its revision.
func (s *Capability) ShowRecovery(next *connector.KeyRecovery) {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc := settings.Floored(s.held, s.floor)
	before := settings.Recovery(doc, s.retained)
	s.retained = nil
	if next != nil {
		copied := *next
		if next.TunnelID != nil {
			id := *next.TunnelID
			copied.TunnelID = &id
		}
		s.retained = &copied
	}
	if !before.Same(settings.Recovery(doc, s.retained)) {
		s.mark()
	}
}
