package handoff

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

// Retire takes no call any more, waits for the changes under way, ends the
// agents' side and then the lifetime, which cuts the reads, and joins them, all within one budget. Of those
// changes only a stop still sends anything. A change or a call that outlasts its
// wait leaves the outcome unknown; the lifetime ends all the same, and its end
// fences what that call can still write. The handoff is ended once: every later
// Retire tells what the first did.
func (c *Capability) Retire(ctx context.Context) error {
	if c == nil {
		return nil
	}
	c.ending.do(func() { c.told = c.end(ctx) })
	return c.told
}

func (c *Capability) end(ctx context.Context) error {
	c.Settle(ctx)
	c.mu.Lock()
	// Without the connector's operations only an owner's call opens a lifetime.
	// Where there was none, the end of the lifetime is not the handoff's to bring
	// on.
	used := c.rights.See || c.used
	calls := c.calls.drained()
	c.mu.Unlock()
	if !used {
		return nil
	}
	// The end of the lifetime is not cut short by the wait for the changes.
	bounded, stop := c.deadlines.WithDeadline(context.WithoutCancel(ctx), c.clock.Now().Add(c.left))
	defer stop()
	var unfinished error
	if !c.settled {
		unfinished = domain.ErrUnknown
	}
	return errors.Join(unfinished, c.dismantle(bounded, func(ctx context.Context) bool { return gate.Wait(ctx, calls) }))
}

// dismantle ends the agents' side before the lifetime and its clients: the
// preparation under way first, then the daemon's commands, then the reads of the
// search for Codex, all within agentDrain. The lifetime is ended under ctx, also
// where that end was not confirmed.
func (c *Capability) dismantle(ctx context.Context, join func(context.Context) bool) error {
	drain, cancel := c.deadlines.WithTimeout(ctx, agentDrain)
	defer cancel()
	agents := c.agents.run(drain)
	daemon := c.daemon.run(drain)
	discovery := c.discovery.run(drain)
	lifetime := errUnnamed
	if c.lifetime != nil {
		lifetime = c.lifetime.Retire(ctx, join)
	}
	return errors.Join(agents, daemon, discovery, lifetime)
}
