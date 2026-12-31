package resume

import connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

// GivesBack admits one start for each live connector that a change ended. It is
// used up whatever the start comes to.
func (s *Capability) GivesBack() connector.Refusal {
	s.mu.lock()
	defer s.mu.unlock()
	switch {
	case s.endedBy == byOwner:
		return connector.RefusedDisconnected
	case s.closed || s.stopping > 0 || s.endedBy != byChange:
		return connector.RefusedStart
	}
	s.endedBy = 0
	return ""
}
