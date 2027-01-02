package codex

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// The same producer can be injected into the Task Provider port without a
// second dispatch/journal owner.
func (c *Client) Dispatch(ctx context.Context, d clientport.Dispatch, progress func(task.Reference) error) (task.Receipt, error) {
	switch d.Intent.Action {
	case task.Create:
		return c.Create(ctx, d, progress)
	case task.Continue:
		return c.Continue(ctx, d, progress)
	case task.Message:
		return c.Message(ctx, d, progress)
	case task.Cancel:
		return c.Cancel(ctx, d, progress)
	}
	return refused("TASK_CONTROL_NOT_QUALIFIED"), domain.ErrUnsupported
}
