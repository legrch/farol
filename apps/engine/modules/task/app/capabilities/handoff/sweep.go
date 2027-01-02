package handoff

import (
	"context"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
)

const (
	collectionWindow = 12 * time.Hour
	collectionPause  = 10 * time.Second
	collectionRead   = 20 * time.Second
)

// watch joins one reader to the profile's handoff, whichever side opened it.
// It keeps no caller or lease, and of a grant only the one of its last look, which
// is rechecked before it is used again. A launch that loses its reply still wakes
// the reader, even if it arrived during the last look at an empty journal.
func (c *Capability) watch(parts *capabilityport.HandoffParts) {
	if !c.rights.See || !c.rights.Create && !c.rights.Control {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	if c.stopReading == nil {
		ctx, cancel := context.WithCancel(context.Background())
		c.stopReading = cancel
		c.wake = make(chan struct{}, 1)
		c.calls.add()
		go c.collect(ctx, parts)
	}
	c.signal()
}

// signal coalesces notifications under the run lock.
func (c *Capability) signal() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// collect sleeps without polling when nothing is outstanding. Each opening,
// publication or dispatch gives unfinished work a bounded window, never a new execution.
func (c *Capability) collect(ctx context.Context, parts *capabilityport.HandoffParts) {
	defer c.leave(false)
	var after string
	var kept *capabilityport.HandoffGrant
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.wake:
		}
		window, end := c.deadlines.WithDeadline(ctx, c.clock.Now().Add(collectionWindow))
		for window.Err() == nil {
			// The caller that woke the reader asks first. A look of the reader
			// would hold the turnstile and leave that caller with saved progress.
			wait, resume := c.deadlines.WithDeadline(window, c.clock.Now().Add(collectionPause))
			woken := false
			select {
			case <-wait.Done():
			case <-c.wake:
				woken = true
				end()
				window, end = c.deadlines.WithDeadline(ctx, c.clock.Now().Add(collectionWindow))
			}
			resume()
			if woken || window.Err() != nil {
				continue
			}
			read, cancel := c.deadlines.WithDeadline(window, c.clock.Now().Add(collectionRead))
			out, err := parts.Observation.Sweep(read, capabilityport.SweepParams{
				After: after,
				Kept:  kept,
			})
			cancel()
			if err != nil {
				break
			}
			kept = out.Grant
			if !out.Unfinished {
				break
			}
			after = out.Last
		}
		end()
	}
}
