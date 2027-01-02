package publication

import (
	"context"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// waits bounds and paces the publication's waits with its injected clock and
// timers. Capability holds one.
type waits struct {
	clock  clientport.RootClock
	timers clientport.Timers
}

// enter takes gate and reports whether it holds it. An interruptible entry
// tries the gate between timer waits and gives up once ctx has ended, so it
// leaves no waiter that could take the gate later. It does not queue for the
// gate: one that is never free when tried is never taken.
func (w *waits) enter(ctx context.Context, gate Gate, interruptible bool) bool {
	if !interruptible {
		gate.Lock()
		return true
	}
	for ctx.Err() == nil {
		if gate.TryLock() {
			return true
		}
		retry, stop := w.timers.Timer(gateRetry)
		select {
		case <-ctx.Done():
		case <-retry:
		}
		stop()
	}
	return false
}

// bound returns parent bounded by d and its stop. One watcher goroutine ends
// the context; stop ends the watcher, joins it and withdraws the timer, so
// nothing outlives the caller.
func (w *waits) bound(parent context.Context, d time.Duration) (context.Context, func()) {
	until := w.clock.CurrentClock().Now().Add(d)
	if earlier, ok := parent.Deadline(); ok && earlier.Before(until) {
		until = earlier
	}
	expired, stopTimer := w.timers.Timer(d)
	b := &bounded{
		Context: parent,
		until:   until,
		done:    make(chan struct{}),
	}
	stop, joined := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(joined)
		select {
		case <-expired:
			b.err = context.DeadlineExceeded
		case <-parent.Done():
			b.err = parent.Err()
		case <-stop:
			b.err = context.Canceled
		}
		close(b.done)
	}()
	// An ended parent ends the bound before it is used, as WithTimeout does.
	if parent.Err() != nil {
		<-b.done
	}
	return b, func() {
		close(stop)
		<-joined
		stopTimer()
	}
}

// gateRetry paces an interruptible wait for a gate.
const gateRetry = 10 * time.Millisecond

// bounded is a context that ends with its parent or after its bound,
// whichever comes first, as context.WithTimeout does, but measured by the
// injected Timers. Its error is the parent's, or DeadlineExceeded when the
// bound expired first. It keeps its parent's values and reports the earlier
// of its parent's deadline and its own.
type bounded struct {
	context.Context
	until time.Time
	done  chan struct{}
	err   error // written once, before done closes
}

// Deadline reports the bound to whatever sizes a wait from it, as a
// WithTimeout child does; no refresh owner reads it today.
func (b *bounded) Deadline() (time.Time, bool) {
	return b.until, true
}

func (b *bounded) Done() <-chan struct{} { return b.done }

// Err is synchronous with the parent, as a WithTimeout child's is: once the
// parent has ended, it waits for the watcher to end this context too.
func (b *bounded) Err() error {
	select {
	case <-b.done:
		return b.err
	default:
	}
	if b.Context.Err() != nil {
		<-b.done
		return b.err
	}
	return nil
}
