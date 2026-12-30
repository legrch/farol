package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// ReleaseCommand is the exact selection returned by the owner's list.
type ReleaseCommand struct{ Target task.Release }

type ReleaseResult struct{ ReleasedAt uint64 }

// Release cannot race the original dispatch. It opens no provider route,
// changes no receipt and sends no stop.
func (o *ownerCalls) Release(ctx context.Context, c ReleaseCommand) (*ReleaseResult, error) {
	target := c.Target
	if !task.ID(target.OperationID) || !task.ID(target.TaskID) || target.Revision == 0 || target.Binding == "" {
		return nil, task.ErrInvalid
	}
	done, err := o.d.Lifetime.Claim(target.OperationID, owner)
	if err != nil {
		return nil, err
	}
	defer done()
	at := o.d.Clock.Now().UnixMilli()
	if at <= 0 {
		return nil, task.ErrUnavailable
	}
	recorded, err := o.d.Journal.Release(ctx, o.d.Origin.OwnerID, target, uint64(at))
	if err != nil {
		return nil, err
	}
	return &ReleaseResult{ReleasedAt: recorded}, nil
}

func (d *Desktop) Release(ctx context.Context, c ReleaseCommand) (*ReleaseResult, error) {
	return own(d.run, true, func(owned ownedTasks) (*ReleaseResult, error) { return owned.Release(ctx, c) })
}
