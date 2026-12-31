package filesystem

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// searchGate is the places in which the searches of one engine run. A search
// that finds none waits for its turn, in the order it came.
type searchGate struct {
	places chan struct{}
	// lease is how long the lease a search runs under lasts at most, and least
	// what must be left of it when a place is taken.
	lease, least time.Duration
}

func newSearchGate() *searchGate {
	return &searchGate{places: make(chan struct{}, searchPlaces), lease: authority.OrdinaryExecutionLifetime, least: searchLeast}
}

// enter takes a place and returns what gives it up, with the end of the lease,
// counted from before the wait: the search must have ended by then. A nil gate
// admits every search and sets it no end.
func (g *searchGate) enter(ctx context.Context) (func(), time.Time, error) {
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
		return nil, end, cancelled(ctx)
	case <-expired.C:
		return nil, end, refusal("WORKSPACE_SEARCH_TIMEOUT")
	}
}
