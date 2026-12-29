package lifecycle

import (
	"context"
	"time"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

type WatchQuery struct{}

type WatchResult struct{ Stopping bool }

// Watch is the waiting read by which a Stop reaches the member. It answers a
// standing Stop at once, and that there is none when its patience is over.
func (c *Connection) Watch(ctx context.Context, _ WatchQuery) (*WatchResult, error) {
	if !c.joined() {
		return nil, domain.ErrUnjoined
	}
	wait := c.Patience
	if wait <= 0 {
		wait = attention
	}
	over, stop := c.Timers.Timer(wait)
	defer stop()
	look, end := c.Timers.Ticker(watch)
	defer end()
	for {
		now, err := c.lifetime.Observe(ctx, ObserveQuery{})
		if err != nil {
			return nil, err
		}
		if now.Stopping {
			return &WatchResult{Stopping: true}, nil
		}
		select {
		case <-now.Raised:
		case <-look:
		case <-over:
			return &WatchResult{}, nil
		case <-ctx.Done():
			return nil, domain.Refused(ctx.Err())
		}
	}
}

const (
	// attention is how long one waiting read is held. The member asks again.
	attention = 5 * time.Second
	// watch is how often a waiting read and a search look for a Stop that another
	// owner of this launch root marked.
	watch = 250 * time.Millisecond
)

// stopping reports a standing Stop. A marker that cannot be read counts as one.
func (c *Connection) stopping(ctx context.Context) bool {
	now, err := c.lifetime.Observe(ctx, ObserveQuery{})
	return err != nil || now.Stopping
}

// endAtStop calls end once a Stop stands, and returns with ctx. Another owner's
// Stop is only its marker, so that is looked at as well.
func (c *Connection) endAtStop(ctx context.Context, raised <-chan struct{}, end func()) {
	look, stop := c.Timers.Ticker(watch)
	defer stop()
	for {
		select {
		case <-raised:
		case <-look:
			if !c.stopping(ctx) {
				continue
			}
		case <-ctx.Done():
			return
		}
		end()
		return
	}
}
