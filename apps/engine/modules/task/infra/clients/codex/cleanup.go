package codex

import (
	"sync"
	"time"

	task "github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// clientProcess retains the original termination result even when proxy.fail
// discards it. Every proxy failure and Close shares this one termination attempt.
type clientProcess struct {
	Process
	once sync.Once
	err  error
}

func (p *clientProcess) Close() error {
	p.once.Do(func() { p.err = p.Process.Close() })
	return p.err
}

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
			c.closeErr = task.ErrUnknown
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
			c.closeErr = task.ErrUnknown
		}
		// A caller's earlier unproved timeout/cancellation remains unknown even
		// if the original child supplies exit proof after that caller returned.
		close(c.closeDone)
		c.mu.Unlock()
	}()
}

// closeBudget is the most Close takes.
const closeBudget = 2 * time.Second
