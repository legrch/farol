package connection

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Abandon is the desktop gone, with or without a Quit of its own: no start sends
// anything more, and a client that is not ready is waited for no longer. A write
// of the client's profile that is under way is still waited for. It waits for
// nothing itself.
func (s *Capability) Abandon(ctx context.Context) {
	s.deps.Starts.Signal(ctx, capabilityport.ConnectionAbandoned)
}
