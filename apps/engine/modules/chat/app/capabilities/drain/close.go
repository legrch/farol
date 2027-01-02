package drain

import (
	"context"
	"errors"
	"time"
)

// Close releases only this run's descriptors, once. It neither unlinks a journal
// claim nor qualifies clean retirement: end of input or an exit alone cannot
// authorize reopen, admission restoration, a new root or recovery of an unknown
// publication. A successor of the previous session retains its receipt, ACK and
// terminal requirements; a fresh admission qualifies new owners separately and
// never reopens this session. A failed step never stops a later one, and the
// failures are joined in step order.
func (c *Capability) Close() error {
	closed := c.deps.Run.Close(c.release)
	// Last: how the stop the closing flush began ended.
	c.deps.Listener.Stopped(closed)
	return closed
}

func (c *Capability) release() error {
	d, ctx := c.deps, context.Background()
	// The arguments are run from the first to the last.
	return errors.Join(
		d.History.Revoke.run(ctx),
		d.Lifetime.Cancel.run(ctx),
		// Nothing is started or checked by itself any more.
		d.Guide.Seal.run(ctx),
		d.Local.Stop.run(ctx),
		d.Connection.Close.run(ctx),
		d.Guide.Close.run(ctx),
		d.Settings.Retire.run(ctx),
		c.withdrawAndCloseHandoff(),
		d.Connector.Shutdown.run(ctx),
		d.Chat.Freeze.run(ctx),
		c.sealContexts(),
		d.Tabs.Close.run(ctx),
		d.Results.Close.run(ctx),
		d.Journal.Close.run(ctx),
		c.handOver(),
		d.Profile.Close.run(ctx),
	)
}

// withdrawAndCloseHandoff ends the access of a closing run before it waits for
// the end of the handoff. The changes of the handoff end first, for what they
// came to is recorded under the publication.
func (c *Capability) withdrawAndCloseHandoff() error {
	d, ctx := c.deps, context.Background()
	settled := d.Handoff.Settle.run(ctx)
	withdrawn := d.Publication.Withdraw.run(ctx)
	return errors.Join(settled, withdrawn, c.Handoff())
}

// sealContexts seals the contexts under a bound of its own, for a close has no
// caller to bound it.
func (c *Capability) sealContexts() error {
	ctx, cancel := c.deps.Deadlines.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return c.deps.Contexts.Seal.run(ctx)
}

// releaseStore ends the tunnel client of this run and only then lets go of the
// profile's store. Where the client's end is not confirmed the store stays held
// until this process ends, which also closes the pipe of the client's anchor.
func (c *Capability) releaseStore() error {
	ctx := context.Background()
	return inOrder(ctx, c.deps.Tunnel.Close, c.deps.Store.Close)
}

// handOver gives up what a successor asks for, in the order it asks. It waits at
// the store first, so all that was given up before the store is free when it
// gets there. Then it claims Chat's root, then the settings mutations.
func (c *Capability) handOver() error {
	d, ctx := c.deps, context.Background()
	return errors.Join(
		c.releaseStore(),
		d.Claims.Handoff.run(ctx),
		d.Claims.Session.run(ctx),
		d.Claims.Mutations.run(ctx),
	)
}
