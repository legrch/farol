package lifecycle

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// Gate is one mutual exclusion lock of a connection's own.
type Gate interface {
	Lock()
	Unlock()
}

// ConnectionDependencies are what one connection is admitted with beside the
// owner of its launch root.
type ConnectionDependencies struct {
	// Gate guards the membership. No other connection has it.
	Gate   Gate
	Fence  capability.ExecutionFence
	Timers client.Timers
	// Work begins one change or command, false while an update holds the
	// authority. Nil where no update is ever asked of these members.
	Work func() (leave func(), begun bool)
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

// AdmitCommand carries the digest of the launch file the connection serves.
type AdmitCommand struct{ Digest string }

type AdmitResult struct{}

// Admit makes the connection a member, once.
func (c *Connection) Admit(ctx context.Context, cmd AdmitCommand) (*AdmitResult, error) {
	c.Gate.Lock()
	defer c.Gate.Unlock()
	switch {
	case c.member != nil || c.left:
		return nil, domain.ErrJoined
	case c.lifetime == nil:
		return nil, domain.ErrAbsent
	}
	joined, err := c.lifetime.Join(ctx, JoinCommand(cmd))
	if err != nil {
		return nil, err
	}
	c.member = joined.Member
	return &AdmitResult{}, nil
}

type DepartCommand struct {
	// EffectsUnresolved keeps the member's marker as history.
	EffectsUnresolved bool
}

type DepartResult struct{}

// Depart ends the membership. It is refused under the member's own calls: the
// lifetime is held until they have returned.
func (c *Connection) Depart(ctx context.Context, cmd DepartCommand) (*DepartResult, error) {
	c.Gate.Lock()
	defer c.Gate.Unlock()
	switch {
	case c.member == nil || c.left:
		return nil, domain.ErrUnjoined
	case c.calls > 0:
		return nil, domain.ErrBusy
	}
	c.left = true
	if _, err := c.lifetime.Leave(ctx, LeaveCommand{Member: c.member, EffectsUnresolved: cmd.EffectsUnresolved}); err != nil {
		return nil, err
	}
	return &DepartResult{}, nil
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

// joined reports a member that has not left.
func (c *Connection) joined() bool {
	c.Gate.Lock()
	defer c.Gate.Unlock()
	return c.member != nil && !c.left
}

// enter counts calls under way, and refuses a new one outside a membership.
func (c *Connection) enter(calls int) bool {
	c.Gate.Lock()
	defer c.Gate.Unlock()
	if calls > 0 && (c.member == nil || c.left) {
		return false
	}
	c.calls += calls
	return true
}
