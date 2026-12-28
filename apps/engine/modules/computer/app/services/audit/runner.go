package audit

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// tick is how often the ends of started processes are looked at.
const tick = 1500 * time.Millisecond

// runner drives the background work of one backend lifetime.
type runner struct {
	cancel context.CancelFunc
	// first is filled by the first stop, which closes asked.
	first, asked chan struct{}
	done         chan struct{}
}

// run makes a turn at each tick until lifetime ends or stop is called.
func run(lifetime context.Context, timers client.Timers, turn func(context.Context)) *runner {
	ctx, cancel := context.WithCancel(lifetime)
	r := &runner{cancel: cancel, first: make(chan struct{}, 1), asked: make(chan struct{}), done: make(chan struct{})}
	due, end := timers.Ticker(tick)
	go func() {
		defer close(r.done)
		defer cancel()
		defer end()
		for {
			select {
			case <-ctx.Done():
				return
			case <-r.asked:
				return
			case <-due:
				// A tick may have been waiting beside the end.
				select {
				case <-ctx.Done():
					return
				case <-r.asked:
					return
				default:
					turn(ctx)
				}
			}
		}
	}()
	return r
}

// stop starts no further turn and waits for the one in progress, so that an end
// it has already read is still recorded. Where ctx ends first that turn is
// cancelled and stop reports false. There is nothing to stop where no work was
// started.
func (r *runner) stop(ctx context.Context) bool {
	if r == nil {
		return true
	}
	select {
	case r.first <- struct{}{}:
		close(r.asked)
	default:
	}
	select {
	case <-r.done:
		return true
	case <-ctx.Done():
		r.cancel()
		return false
	}
}
