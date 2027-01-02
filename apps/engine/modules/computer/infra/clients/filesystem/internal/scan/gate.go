package scan

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem/internal/walk"
)

// Gate is the places in which the searches of one engine run. A search
// that finds none waits for its turn, in the order it came.
type Gate struct {
	places chan struct{}
	// lease is how long the lease a search runs under lasts at most, and least
	// what must be left of it when a place is taken.
	lease time.Duration
	least time.Duration
}

// NewGate is a gate with free places.
func NewGate(places int, lease, least time.Duration) *Gate {
	return &Gate{
		places: make(chan struct{}, places),
		lease:  lease,
		least:  least,
	}
}

// Enter takes a place and returns what gives it up, with the end of the lease,
// counted from before the wait: the search must have ended by then. A nil gate
// admits every search and sets it no end.
func (g *Gate) Enter(ctx context.Context) (func(), time.Time, error) {
	if g == nil {
		return func() {}, time.Time{}, nil
	}
	end := time.Now().Add(g.lease)
	expired := time.NewTimer(g.lease - g.least)
	defer expired.Stop()
	select {
	case g.places <- struct{}{}:
		return func() { <-g.places }, end, nil
	case <-ctx.Done():
		return nil, end, walk.Cancelled(ctx)
	case <-expired.C:
		return nil, end, walk.Refusal("WORKSPACE_SEARCH_TIMEOUT")
	}
}
