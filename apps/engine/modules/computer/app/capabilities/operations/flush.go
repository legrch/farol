package operations

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Flush is that of the log. The background work goes on.
func (c *Capability) Flush(ctx context.Context, writer string, counters []byte) (saved bool, err error) {
	result, err := writing(ctx, c.calls, func(ctx context.Context, _ func() bool) (*bool, error) {
		saved, err := c.Log.Flush(ctx, capabilityport.FlushParams{
			Writer:   writer,
			Counters: counters,
		})
		return &saved, err
	})
	if err != nil {
		return false, err
	}
	return *result, nil
}
