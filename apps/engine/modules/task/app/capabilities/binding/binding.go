// Package binding holds one turn's runtime to the binding composition selected.
package binding

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type pinned struct {
	selected task.Binding
	delegate peer.Authority
}

// Pin keeps one already selected route on its binding. The delegate still owns
// fresh physical, account, model and parent authority; a changed resolver cannot
// substitute a model.
func Pin(selected task.Binding, delegate peer.Authority) peer.Authority {
	return pinned{selected: selected, delegate: delegate}
}

func (a pinned) Resolve(ctx context.Context, q task.Selection) (task.Binding, error) {
	b, err := a.delegate.Resolve(ctx, q)
	if err != nil {
		return task.Binding{}, err
	}
	if b != a.selected {
		return task.Binding{}, task.ErrIdentity
	}
	return b, nil
}
func (a pinned) Recheck(ctx context.Context, b task.Binding) error {
	if b != a.selected {
		return task.ErrIdentity
	}
	return a.delegate.Recheck(ctx, b)
}
func (a pinned) RecheckParent(ctx context.Context, p task.Parent) error {
	return a.delegate.RecheckParent(ctx, p)
}
