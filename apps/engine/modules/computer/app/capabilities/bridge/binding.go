package bridge

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// Binding is the open session's. A close that ended unknown leaves it: the
// session is not known to be closed.
func (s *Capability) Binding() (wire.Binding, bool) {
	s.State.Lock()
	defer s.State.Unlock()
	if s.current == nil {
		return wire.Binding{}, false
	}
	return *s.current, true
}
