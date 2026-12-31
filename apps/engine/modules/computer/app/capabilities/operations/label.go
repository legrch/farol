package operations

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// labelled is the index as a call answered it.
type labelled struct {
	current []audit.Label
	saved   bool
}

// Label is that of the log.
func (c *Capability) Label(ctx context.Context, set bool, workspaces []audit.Label) (current []audit.Label, saved bool, err error) {
	result, err := writing(ctx, c.calls, func(ctx context.Context, _ func() bool) (*labelled, error) {
		current, saved, err := c.Log.Label(ctx, set, workspaces)
		return &labelled{current, saved}, err
	})
	if err != nil {
		return nil, false, err
	}
	return result.current, result.saved, nil
}
