package resume

import "github.com/legrch/farol/apps/engine/modules/computer/domain"

// GivesBack admits one start for each live connector that a change ended. It is
// used up whatever the start comes to.
func (s *Capability) GivesBack() domain.ConnectorRefusal {
	s.mu.lock()
	defer s.mu.unlock()
	switch {
	case s.endedBy == byOwner:
		return domain.ErrConnectorDisconnected
	case s.closed || s.stopping > 0 || s.endedBy != byChange:
		return domain.ErrConnectorStart
	}
	s.endedBy = 0
	return ""
}
