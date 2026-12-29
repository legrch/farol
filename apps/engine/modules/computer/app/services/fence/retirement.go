package fence

import (
	"context"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

type ReleaseKeptCommand struct{}

type ReleaseKeptResult struct{}

// Release gives the drain up. Without one there is nothing to give up. One whose
// release failed counts as given up.
func (k *Kept) Release(context.Context, ReleaseKeptCommand) (*ReleaseKeptResult, error) {
	if err := k.give(); err != nil {
		return nil, domain.ErrRelease
	}
	return &ReleaseKeptResult{}, nil
}

func (k *Kept) give() error {
	k.turn <- struct{}{}
	defer func() { <-k.turn }()
	if k.held == nil {
		return nil
	}
	held := k.held
	k.held = nil
	return held.Release()
}

// Close is the peer gone: what it held is given up, and it takes no more.
func (k *Kept) Close() error {
	k.turn <- struct{}{}
	k.closed = true
	<-k.turn
	return k.give()
}
