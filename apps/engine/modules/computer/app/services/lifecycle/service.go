// Package lifecycle is the membership of one connection in the Computer MCP
// lifetime under one launch root: it joins, serves its calls inside the
// execution fence, hears of a Stop and leaves.
package lifecycle

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// gate is one mutual exclusion lock of a connection's own.
type gate interface {
	Lock()
	Unlock()
}

// Dependencies are what one connection is admitted with.
type Dependencies struct {
	// gate guards the membership. No other connection has it.
	Gate gate
	// Root is nil where the launch has no root to admit to: every join is
	// refused, and with it every call.
	Root   capability.LaunchRoot
	Fence  capability.ExecutionFence
	Timers client.Timers
	// Patience bounds one waiting read; zero is five seconds.
	Patience time.Duration
}

// Service is the membership of one connection. A connection is a member of
// the launch root: it joins before anything else, every call of it but the
// records of its own work runs inside the execution fence, and the core holds the
// shared lifetime for it until it leaves or ends.
type Service struct {
	deps Dependencies

	// The gate guards the rest.
	member capability.LaunchMember
	left   bool
	// calls are the calls under way that a departure would leave behind.
	calls int
}

// New is the membership of a new connection to a launch root.
func New(d Dependencies) *Service {
	return &Service{deps: d}
}

// watch is how often a waiting read and a search look for a Stop that another
// owner of this launch root marked.
const watch = 250 * time.Millisecond

// stopping reports a standing Stop. A marker that cannot be read counts as one.
func (c *Service) stopping(ctx context.Context) bool {
	now, err := c.deps.Root.Observe(ctx)
	return err != nil || now.Stopping
}
