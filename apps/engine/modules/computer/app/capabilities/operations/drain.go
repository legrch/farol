package operations

import (
	"context"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// drainBound is how long the closing flush waits for the background turn: the
// writer's own wait for the answer is as short.
const drainBound = 500 * time.Millisecond

// Drain is the flush of a closing backend. The background work ends first, so
// that what it appends is on disk before the answer, and then the record of the
// core's own stop begins. saved says that the counters were stored, drained that
// the background work ended in time.
func (c *Capability) Drain(ctx context.Context, writer string, counters []byte) (saved, drained bool, err error) {
	drained = c.end(ctx, drainBound)
	result, err := writing(ctx, c.calls, func(ctx context.Context, _ func() bool) (*bool, error) {
		// A start that is not written is already counted and never holds the
		// flush back.
		c.Log.Lost(c.calls.owed())
		_, _ = c.Log.Stop(ctx)
		saved, err := c.Log.Flush(ctx, capabilityport.FlushParams{
			Writer:   writer,
			Counters: counters,
		})
		return &saved, err
	})
	if err != nil {
		return false, false, err
	}
	return *result, drained, nil
}
