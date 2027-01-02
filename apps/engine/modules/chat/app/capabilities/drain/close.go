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
	revoked := d.Chat.RevokeHistory(ctx)
	c.stopLocalCommands()
	// The arguments are run from the first to the last.
	return errors.Join(
		revoked,
		d.Run.CancelLifetime(ctx),
		// Nothing is started or checked by itself any more.
		d.Computer.SealGuide(ctx),
		d.Computer.StopLocalConnector(ctx),
		d.Computer.CloseConnection(ctx),
		d.Computer.CloseGuide(ctx),
		d.Computer.RetireSettings(ctx),
		c.withdrawAndCloseHandoff(),
		d.Computer.ShutdownConnector(ctx),
		d.Chat.FreezeAdmissions(ctx),
		c.sealContexts(),
		d.Chat.CloseTabs(ctx),
		d.Chat.CloseResults(ctx),
		d.Chat.CloseJournal(ctx),
		c.handOver(),
		d.Run.CloseProfile(ctx),
	)
}

// stopLocalCommands stops local Claude while the run's lifetime, which collects
// the ends of its commands, is still live. Its error is dropped: the stop after
// the cancel joins the same worker and reports how it ended.
func (c *Capability) stopLocalCommands() {
	ctx, cancel := c.deps.Deadlines.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = c.deps.Computer.StopLocalConnector(ctx)
}

// withdrawAndCloseHandoff ends the access of a closing run before it waits for
// the end of the handoff. The changes of the handoff end first, for what they
// came to is recorded under the publication.
func (c *Capability) withdrawAndCloseHandoff() error {
	d, ctx := c.deps, context.Background()
	settled := d.Task.SettleHandoff(ctx)
	withdrawn := d.Computer.WithdrawPublication(ctx)
	return errors.Join(settled, withdrawn, c.Handoff())
}

// sealContexts seals the contexts under a bound of its own, for a close has no
// caller to bound it.
func (c *Capability) sealContexts() error {
	ctx, cancel := c.deps.Deadlines.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return c.deps.Chat.SealContexts(ctx)
}

// releaseStore ends the tunnel client of this run and only then lets go of the
// profile's store. Where the client's end is not confirmed the store stays held
// until this process ends, which also closes the pipe of the client's anchor.
func (c *Capability) releaseStore() error {
	ctx := context.Background()
	return inOrder(ctx, c.deps.Computer.CloseTunnel, c.deps.Computer.CloseStore)
}

// handOver gives up what a successor asks for, in the order it asks. It waits at
// the store first, so all that was given up before the store is free when it
// gets there. Then it claims Chat's root, then the settings mutations.
func (c *Capability) handOver() error {
	d, ctx := c.deps, context.Background()
	return errors.Join(
		c.releaseStore(),
		d.Chat.CloseHandoffStore(ctx),
		d.Chat.CloseFreshSession(ctx),
		d.Computer.CloseMutationStore(ctx),
	)
}
