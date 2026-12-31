package operations

import (
	"context"
)

// Notice is that of the log.
func (c *Capability) Notice(ctx context.Context) (recorded bool, err error) {
	result, err := writing(ctx, c.calls, func(ctx context.Context, _ func() bool) (*bool, error) {
		recorded, err := c.Log.Notice(ctx)
		return &recorded, err
	})
	if err != nil {
		return false, err
	}
	return *result, nil
}
