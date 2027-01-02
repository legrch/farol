package publication

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Identity reads the identity this root was built for, from the root each time.
// It takes no gate: the identity is fixed for the root's life. A root that is
// absent has none.
func (s *Capability) Identity() authority.PublicationIdentity {
	if s == nil {
		return authority.PublicationIdentity{}
	}
	return s.identity.PublicationIdentity()
}
