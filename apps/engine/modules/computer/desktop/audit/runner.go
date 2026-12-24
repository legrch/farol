package audit

import (
	"context"
	"sync"
	"time"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/audit"
)

// tick is how often the ends of started processes are looked at.
const tick = 1500 * time.Millisecond

// Runner drives the background work of one backend lifetime.
type Runner struct {
	cancel context.CancelFunc
	once   sync.Once
	asked  chan struct{}
	done   chan struct{}
}

// Run starts the work; it ends with lifetime or with Stop. A turn that fails
// changes nothing and the next one starts afresh. A launch with no log has no
// work to start.
func Run(lifetime context.Context, log *service.Service) *Runner {
	if log.Repository == nil {
		return nil
	}
	return start(lifetime, tick, func(ctx context.Context) {
		_, _ = log.Observe(ctx, service.ObserveCommand{})
	})
}

func start(lifetime context.Context, every time.Duration, turn func(context.Context)) *Runner {
	ctx, cancel := context.WithCancel(lifetime)
	runner := &Runner{cancel: cancel, asked: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(runner.done)
		defer cancel()
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-runner.asked:
				return
			case <-ticker.C:
				turn(ctx)
			}
		}
	}()
	return runner
}

// Stop starts no further turn and waits for the one in progress, so that an end
// it has already read is still recorded. Where ctx ends first that turn is
// cancelled and Stop reports false.
func (r *Runner) Stop(ctx context.Context) bool {
	if r == nil {
		return true
	}
	r.once.Do(func() { close(r.asked) })
	select {
	case <-r.done:
		return true
	case <-ctx.Done():
		r.cancel()
		return false
	}
}
