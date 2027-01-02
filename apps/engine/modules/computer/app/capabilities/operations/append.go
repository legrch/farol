package operations

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// Append is that of the log. The work of a call that writes does not end with
// its caller, and goes on past an answer that was given up.
func (c *Capability) Append(ctx context.Context, writer string, items []audit.Item, counters []byte) (entries []string, saved bool, err error) {
	result, err := writing(ctx, c.calls, func(ctx context.Context, givenUp func() bool) (*capabilityport.AppendResult, error) {
		return c.Log.Append(ctx, capabilityport.AppendParams{
			Writer:   writer,
			Items:    items,
			Counters: counters,
			GivenUp:  givenUp,
		})
	})
	if err != nil {
		return nil, false, err
	}
	return result.Entries, result.Saved, nil
}
