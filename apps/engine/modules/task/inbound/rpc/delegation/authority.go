package delegation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// boundAuthority is the authority of one already selected route.
type boundAuthority struct {
	selected task.Binding
	delegate peer.Authority
}

var _ peer.Authority = (*boundAuthority)(nil)

// bindAuthority keeps one already selected route on its binding. The delegate still owns
// fresh physical, account, model and parent authority; a changed resolver cannot
// substitute a model.
func bindAuthority(selected task.Binding, delegate peer.Authority) *boundAuthority {
	return &boundAuthority{selected: selected, delegate: delegate}
}

func (c *boundAuthority) Resolve(ctx context.Context, q task.Selection) (task.Binding, error) {
	b, err := c.delegate.Resolve(ctx, q)
	if err != nil {
		return task.Binding{}, err
	}
	if b != c.selected {
		return task.Binding{}, task.ErrIdentity
	}
	return b, nil
}

func (c *boundAuthority) Recheck(ctx context.Context, b task.Binding) error {
	if b != c.selected {
		return task.ErrIdentity
	}
	return c.delegate.Recheck(ctx, b)
}

// RecheckParent leaves the parent to the delegate: the selection names no parent.
func (c *boundAuthority) RecheckParent(ctx context.Context, p task.Parent) error {
	return c.delegate.RecheckParent(ctx, p)
}
