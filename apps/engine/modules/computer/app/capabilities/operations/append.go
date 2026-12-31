package operations

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// appended is what one append answered.
type appended struct {
	entries []string
	saved   bool
}

// Append is that of the log. The work of a call that writes does not end with
// its caller, and goes on past an answer that was given up.
func (c *Capability) Append(ctx context.Context, writer string, items []audit.Item, counters []byte) (entries []string, saved bool, err error) {
	result, err := writing(ctx, c.calls, func(ctx context.Context, givenUp func() bool) (*appended, error) {
		entries, saved, err := c.Log.Append(ctx, writer, items, counters, givenUp)
		return &appended{entries, saved}, err
	})
	if err != nil {
		return nil, false, err
	}
	return result.entries, result.saved, nil
}
