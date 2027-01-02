package tunnel

import (
	"context"
)

// Left proves that no client of an earlier owner runs. Before the desktop named
// the host there is no owner to ask. The factory checks the same lock and refuses
// whoever holds it, and signals nobody.
func (c *Capability) Left(ctx context.Context) error {
	if _, known := c.hosted(); !known && c.deps.Factory != nil {
		return c.unowned()
	}
	owner, err := c.named()
	if err != nil {
		return err
	}
	return owner.Left(ctx)
}
