package lifecycle

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

// Opening opens one physical journal in either of the two ways its handoff
// owner may ask for and keeps the writer; a failed opening keeps none.
type Opening struct {
	Root    Root
	Limits  Limits
	Journal *Repo
}

var _ repoport.JournalOpening = (*Opening)(nil)

func (o *Opening) CreateJournal(ctx context.Context) (err error) {
	o.Journal, err = New(ctx, o.Root, o.Limits)
	return err
}

func (o *Opening) SucceedJournal(ctx context.Context, p repoport.SucceedJournalParams) (err error) {
	o.Journal, err = NewAfterRetirement(ctx, o.Root, p.Next, o.Limits, p.Origin)
	return err
}
