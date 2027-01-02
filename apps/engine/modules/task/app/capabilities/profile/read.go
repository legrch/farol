package profile

import (
	"context"
	"errors"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

func (c *Capability) Read(ctx context.Context, in capabilityport.HandoffScope, read func(context.Context, capabilityport.HandoffTurn, capabilityport.SelectedJournal) error) error {
	if err := c.seal(ctx, &in); err != nil {
		return err
	}
	reused, err := c.observe(ctx, in, read)
	if reused && errors.Is(err, domain.ErrUnknown) && ctx.Err() == nil {
		// The client may have lost its connection long before this call.
		_, err = c.observe(ctx, in, read)
	}
	return err
}
