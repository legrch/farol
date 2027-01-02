package lifecycle

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// Revision is the current one, the order of what an owner is asked against its
// Stops: the owner's lifetime and the number of its newest Stop. A preparation
// and a confirmation carry the one their asker saw last, so that neither speaks
// over a Stop its asker does not know of. It reads no marker, and neither stops
// nor confirms again.
func (s *Capability) Revision(context.Context) (connector.StartRevision, error) {
	var now capabilityport.LaunchState
	s.with(func(state *lifecycle.State) { now = s.proof(state) })
	return now.Revision, nil
}
