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

// ConnectionDependencies are what one connection is admitted with beside the
// owner of its launch root.
type ConnectionDependencies struct {
	// gate guards the membership. No other connection has it.
	Gate   gate
	Fence  capability.ExecutionFence
	Timers client.Timers
	// Patience bounds one waiting read; zero is five seconds.
	Patience time.Duration
}

// lifetime is the owner of the launch root's lifetime as a member asks it.
type lifetime interface {
	Join(context.Context, JoinCommand) (*JoinResult, error)
	Leave(context.Context, LeaveCommand) (*LeaveResult, error)
	Drop(context.Context, DropCommand) (*DropResult, error)
	Observe(context.Context, ObserveQuery) (*ObserveResult, error)
}

// Connection is the membership of one connection. A connection is a member of
// the launch root: it joins before anything else, every call of it but the
// records of its own work runs inside the execution fence, and the core holds the
// shared lifetime for it until it leaves or ends.
type Connection struct {
	ConnectionDependencies

	// lifetime is nil where the launch has no root to admit to.
	lifetime lifetime

	// The gate guards the rest.
	member *Member
	left   bool
	// calls are the calls under way that a departure would leave behind.
	calls int
}

// Connect is the membership of a new connection to the launch root of s. A nil s
// is a launch without one: every join is refused, and with it every call.
func Connect(s *Service, d ConnectionDependencies) *Connection {
	c := &Connection{ConnectionDependencies: d}
	if s != nil {
		c.lifetime = s
	}
	return c
}

// End is a connection that is gone, with every call of it returned. One that
// did not leave, or whose departure was not recorded, is a member that crashed:
// its marker stays as history and its hold on the lifetime goes.
func (c *Connection) End() {
	c.Gate.Lock()
	defer c.Gate.Unlock()
	if c.member == nil {
		return
	}
	c.left = true
	// There is no caller left to tell.
	_, _ = c.lifetime.Drop(context.Background(), DropCommand{Member: c.member})
}

const (
	// attention is how long one waiting read is held. The member asks again.
	attention = 5 * time.Second
	// watch is how often a waiting read and a search look for a Stop that another
	// owner of this launch root marked.
	watch = 250 * time.Millisecond
)

// stopping reports a standing Stop. A marker that cannot be read counts as one.
func (c *Connection) stopping(ctx context.Context) bool {
	now, err := c.lifetime.Observe(ctx, ObserveQuery{})
	return err != nil || now.Stopping
}
