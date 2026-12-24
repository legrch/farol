package filesystem

import (
	"context"
	"time"

	"github.com/legrch/farol/modules/computer/domain/authority"
)

// searchGate is the places in which the searches of one engine run. A search
// that finds none waits for its turn, in the order it came.
type searchGate struct {
	places chan struct{}
	// wait is as long as an ordinary execution lease: a search that waited it
	// out has none left to disclose its result under.
	wait time.Duration
}

func newSearchGate() *searchGate {
	return &searchGate{places: make(chan struct{}, searchPlaces), wait: authority.OrdinaryExecutionLifetime}
}

// enter takes a place and returns what gives it up. A nil gate admits every
// search.
func (g *searchGate) enter(ctx context.Context) (func(), error) {
	if g == nil {
		return func() {}, nil
	}
	expired := time.NewTimer(g.wait)
	defer expired.Stop()
	select {
	case g.places <- struct{}{}:
		return func() { <-g.places }, nil
	case <-ctx.Done():
		return nil, cancelled(ctx)
	case <-expired.C:
		return nil, refusal("WORKSPACE_SEARCH_TIMEOUT")
	}
}
