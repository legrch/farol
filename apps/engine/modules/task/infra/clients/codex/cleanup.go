package codex

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

// scheduleCleanup starts only after the original Launch has registered its
// result. It never waits on the read gate or holds the mutex during process IO.
// The first Close's budget is fixed; late registration cannot renew it.
func (c *Client) scheduleCleanup() {
	c.mu.Lock()
	if !c.closeStarted || c.launching || c.cleanupStarted {
		c.mu.Unlock()
		return
	}
	c.cleanupStarted = true
	conn, launchErr, ctx, cancel := c.connection, c.launchErr, c.closeCtx, c.closeCancel
	if conn == nil {
		if launchErr != nil {
			c.closeErr = domain.ErrUnknown
		}
		close(c.closeDone)
		c.mu.Unlock()
		cancel()
		return
	}
	c.mu.Unlock()
	go func() {
		defer cancel()
		conn.fail()
		// This reads the wrapper's retained result, never another termination.
		terminationErr := conn.process.Close()
		exitErr := conn.process.Wait(ctx)
		c.mu.Lock()
		deadline, bounded := ctx.Deadline()
		// Timer cancellation delivery may lag the deadline. A late proof is
		// still late even when the original context has not notified us yet.
		if launchErr != nil || terminationErr != nil || exitErr != nil || ctx.Err() != nil || bounded && !time.Now().Before(deadline) {
			c.closeErr = domain.ErrUnknown
		}
		// A caller's earlier unproved timeout/cancellation remains unknown even
		// if the original child supplies exit proof after that caller returned.
		close(c.closeDone)
		c.mu.Unlock()
	}()
}

// closeBudget is the most Close takes.
const closeBudget = 2 * time.Second
