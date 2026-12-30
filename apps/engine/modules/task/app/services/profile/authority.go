package profile

import (
	"context"

	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// authority withdraws a turn's delegated authority with its lifetime and joins
// the initiating parent selected for that turn to the parent check.
type authority struct {
	profile  *Service
	delegate peerport.Authority
	parent   peerport.ProfileParent
}

func (a authority) Resolve(ctx context.Context, s task.Selection) (task.Binding, error) {
	if err := a.profile.available(ctx); err != nil {
		return task.Binding{}, err
	}
	b, err := a.delegate.Resolve(ctx, s)
	if err != nil {
		return task.Binding{}, err
	}
	if err = a.profile.available(ctx); err != nil {
		return task.Binding{}, err
	}
	return b, nil
}

func (a authority) Recheck(ctx context.Context, b task.Binding) error {
	if err := a.profile.available(ctx); err != nil {
		return err
	}
	if err := a.delegate.Recheck(ctx, b); err != nil {
		return err
	}
	return a.profile.available(ctx)
}

func (a authority) RecheckParent(ctx context.Context, parent task.Parent) error {
	if err := a.profile.available(ctx); err != nil {
		return err
	}
	if err := a.delegate.RecheckParent(ctx, parent); err != nil {
		return err
	}
	if err := a.parent.RecheckParent(ctx, parent); err != nil {
		return err
	}
	return a.profile.available(ctx)
}
