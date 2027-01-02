package lifecycle

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

type WatchQuery struct{}

type WatchResult struct {
	Stopping bool
}

// Watch is the waiting read by which a Stop reaches the member. It answers a
// standing Stop at once, and that there is none when its patience is over.
func (c *Service) Watch(ctx context.Context, _ WatchQuery) (*WatchResult, error) {
	if !c.joined() {
		return nil, domain.ErrLifecycleUnjoined
	}
	wait := c.deps.Patience
	if wait <= 0 {
		wait = attention
	}
	over, stop := c.deps.Timers.Timer(wait)
	defer stop()
	look, end := c.deps.Timers.Ticker(watch)
	defer end()
	for {
		now, err := c.deps.Root.Observe(ctx)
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
			return nil, lifecycle.Refused(ctx.Err())
		}
	}
}

// attention is how long one waiting read is held. The member asks again.
const attention = 5 * time.Second

// joined reports a member that has not left.
func (c *Service) joined() bool {
	c.deps.Gate.Lock()
	defer c.deps.Gate.Unlock()
	return c.member != nil && !c.left
}
