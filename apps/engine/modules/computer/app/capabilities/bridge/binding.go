package bridge

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// Binding is the open session's. A close that ended unknown leaves it: the
// session is not known to be closed.
func (s *Capability) Binding() (identity.Binding, bool) {
	s.State.Lock()
	defer s.State.Unlock()
	if s.current == nil {
		return identity.Binding{}, false
	}
	return *s.current, true
}
