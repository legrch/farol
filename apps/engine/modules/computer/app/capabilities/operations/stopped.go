package operations

import (
	"context"
	"time"
)

// stoppedBound is how long a closing backend waits to record the end of its
// own stop. The desktop ends a core one second after closing its pipe.
const stoppedBound = 300 * time.Millisecond

// Stopped records the end of the stop that Drain began, after the other owners
// closed; confirmed is that all of them did. A closed log still takes it, and one
// that is stalled keeps only the start.
func (c *Capability) Stopped(confirmed bool) {
	ctx, cancel := within(context.Background(), c.Timers, stoppedBound)
	defer cancel()
	_, _ = begin(ctx, context.Background(), c.calls, true, func(ctx context.Context, _ func() bool) (*bool, error) {
		c.Log.Lost(c.calls.owed())
		recorded, err := c.Log.Stopped(ctx, confirmed)
		return &recorded, err
	})
}
