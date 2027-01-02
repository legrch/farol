package bridge

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Last is the open session, or the last one whose close was acknowledged with
// why it was closed.
func (s *Capability) Last() connector.Session {
	s.State.Lock()
	defer s.State.Unlock()
	switch {
	case s.current != nil:
		return connector.Session{
			Binding: *s.current,
			Open:    true,
		}
	case s.closure != nil:
		return connector.Session{
			Binding: s.closure.Binding,
			Ended:   s.ended,
		}
	}
	return connector.Session{}
}
