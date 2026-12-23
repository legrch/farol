package audit

import (
	"context"
	"time"

	service "github.com/legrch/farol/modules/computer/app/services/audit"
)

// tick is how often the ends of started processes are looked at.
const tick = 1500 * time.Millisecond

// Runner drives the background work of one backend lifetime.
type Runner struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// Run starts the work; it ends with lifetime or with Stop. A turn that fails
// changes nothing and the next one starts afresh. A launch with no log has no
// work to start.
func Run(lifetime context.Context, log *service.Service) *Runner {
	if log.Repository == nil {
		return nil
	}
	ctx, cancel := context.WithCancel(lifetime)
	runner := &Runner{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(runner.done)
		ticker := time.NewTicker(tick)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_, _ = log.Observe(ctx, service.ObserveCommand{})
			}
		}
	}()
	return runner
}

// Stop ends the work and waits for the turn in progress. It reports false where
// ctx ended first.
func (r *Runner) Stop(ctx context.Context) bool {
	if r == nil {
		return true
	}
	r.cancel()
	select {
	case <-r.done:
		return true
	case <-ctx.Done():
		return false
	}
}
