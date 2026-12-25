package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

// Opening opens one physical journal in either of the two ways its handoff
// owner may ask for and keeps the writer; a failed opening keeps none.
type Opening struct {
	Root    Root
	Limits  Limits
	Journal *Repository
}

var _ repo.JournalOpening = (*Opening)(nil)

func (o *Opening) Create(ctx context.Context) (err error) {
	o.Journal, err = New(ctx, o.Root, o.Limits)
	return err
}

func (o *Opening) Succeed(ctx context.Context, next journal.Scope, origin repo.CleanRetirement) (err error) {
	o.Journal, err = NewAfterRetirement(ctx, o.Root, next, o.Limits, origin)
	return err
}
