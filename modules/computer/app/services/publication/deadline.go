package publication

import (
	"context"
	"time"
)

// bounded is a context that ends with its parent or after its bound,
// whichever comes first, as context.WithTimeout does, but measured by the
// injected Timers. Its error is the parent's, or DeadlineExceeded when the
// bound expired first. It keeps its parent's values and deadline.
type bounded struct {
	context.Context
	done chan struct{}
	err  error // written once, before done closes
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

// bound returns parent bounded by d and its stop. One watcher goroutine ends
// the context; stop ends the watcher, joins it and withdraws the timer, so
// nothing outlives the caller.
func (s *Service) bound(parent context.Context, d time.Duration) (context.Context, func()) {
	expired, stopTimer := s.timers.Timer(d)
	b := &bounded{Context: parent, done: make(chan struct{})}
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
	return b, func() {
		close(stop)
		<-joined
		stopTimer()
	}
}
