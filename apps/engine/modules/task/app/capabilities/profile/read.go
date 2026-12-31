package profile

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (c *Capability) Read(ctx context.Context, in capability.HandoffScope, read func(context.Context, capability.HandoffTurn, repo.SelectedJournal) error) error {
	if err := c.seal(ctx, &in); err != nil {
		return err
	}
	reused, err := c.observe(ctx, in, read)
	if reused && errors.Is(err, task.ErrUnknown) && ctx.Err() == nil {
		// The client may have lost its connection long before this call.
		_, err = c.observe(ctx, in, read)
	}
	return err
}
