package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

// Opening opens one physical journal in either of the two ways its handoff
// owner may ask for and keeps the writer; a failed opening keeps none.
type Opening struct {
	Root    Root
	Limits  Limits
	Journal *Repo
}

var _ repo.JournalOpening = (*Opening)(nil)

func (o *Opening) Create(ctx context.Context) (err error) {
	o.Journal, err = New(ctx, o.Root, o.Limits)
	return err
}

func (o *Opening) Succeed(ctx context.Context, p repo.SucceedParams) (err error) {
	o.Journal, err = NewAfterRetirement(ctx, o.Root, p.Next, o.Limits, p.Origin)
	return err
}
