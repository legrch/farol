package connection

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Commanded says that a command which this owner does not run begins, or that it
// was answered. It expires what was observed as such a command begins, and looks
// again once it was answered: it may have left a file mark or ended one, or found
// the transport failed. No caller ends the context of this word.
func (s *Capability) Commanded(ctx context.Context, answered bool) {
	ctx = context.WithoutCancel(ctx)
	if answered {
		s.deps.Resume.Answered()
		s.followUp()
	} else {
		s.cancelOwed()
		s.deps.Starts.Signal(ctx, capabilityport.ConnectionChanging)
	}
	s.move()
}
