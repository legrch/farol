package codex

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

func (c *Client) Supports(parent context.Context, b task.Binding) (task.Capabilities, error) {
	ctx, leave, err := c.enter(parent)
	if err != nil {
		return task.Capabilities{}, err
	}
	defer leave()
	if b != c.selection.Binding {
		return task.Capabilities{}, domain.ErrIdentity
	}
	if c.blocked {
		return task.Capabilities{}, domain.ErrUnavailable
	}
	if c.dispatchRecheck == nil || !c.selection.FullShell && !c.selection.StopOnly {
		return task.Capabilities{}, domain.ErrUnsupported
	}
	if _, err := c.qualify(ctx); err != nil {
		return task.Capabilities{}, err
	}
	starts := !c.selection.StopOnly
	return task.Capabilities{
		Create:   starts,
		Continue: selectionclient.ValidFollowup(c.followup, c.selection),
		Message:  starts,
		Cancel:   selectionclient.ValidInterrupt(c.interrupt, c.selection),
	}, nil
}
