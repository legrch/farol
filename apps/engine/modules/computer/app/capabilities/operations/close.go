package operations

import (
	"context"
	"time"
)

const (
	// stopBound is how long a closing backend waits for the background turn.
	stopBound = 2 * time.Second
	// joinBound is how long a closing backend waits for the calls' work before
	// the owners it uses are released, within the same second.
	joinBound = 500 * time.Millisecond
)

// Close ends the background work of a closing backend and joins the calls'.
// After it no call begins.
func (c *Capability) Close() {
	c.end(context.Background(), stopBound)
	ctx, cancel := within(context.Background(), c.Timers, joinBound)
	defer cancel()
	c.calls.join(ctx)
}

// join refuses further work and waits for what is under way, until ctx ends.
func (c *calls) join(ctx context.Context) {
	c.gate.Lock()
	c.closed = true
	if c.working == 0 {
		c.gate.Unlock()
		return
	}
	if c.idle == nil {
		c.idle = make(chan struct{})
	}
	idle := c.idle
	c.gate.Unlock()
	select {
	case <-idle:
	case <-ctx.Done():
	}
}
