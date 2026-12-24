package cli

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
)

// ErrAbandoned is a start that was given up when asked and left nothing open.
var ErrAbandoned = errors.New("start_abandoned")

// errAsked is why the context of a start given up by SIGTERM ended.
var errAsked = errors.New("start_asked_to_stop")

// terminated is the status a shell gives a process that SIGTERM ended.
const terminated = 128 + int(syscall.SIGTERM)

// The states of a start. It leaves the first one once, for either of the others.
const (
	underWay int32 = iota
	composed
	givenUp
)

type starting struct{ state atomic.Int32 }

type startingKey struct{}

// Abandonable is the context of a start that SIGTERM gives up: the context ends
// and the start goes back the way a failed one does. Once Composed says the
// start is over, the signal ends the process through exit, as it always did.
// The signal stays notified until release, so a process it ends by itself had
// not come this far and had written nothing.
func Abandonable(exit func(code int)) (context.Context, func()) {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM)
	start, released := &starting{}, make(chan struct{})
	ctx, cancel := context.WithCancelCause(context.WithValue(context.Background(), startingKey{}, start))
	go func() {
		for {
			select {
			case <-released:
				return
			case <-signals:
				if !start.state.CompareAndSwap(underWay, givenUp) && start.state.Load() == composed {
					exit(terminated)
					return
				}
				cancel(errAsked)
			}
		}
	}()
	return ctx, func() {
		signal.Stop(signals)
		close(released)
		cancel(nil)
	}
}

// Composed says that the start of ctx is over: nothing gives it up any more.
// False when it was given up first: what it composed has an ended context, so
// it is closed and not served.
func Composed(ctx context.Context) bool {
	start, ok := ctx.Value(startingKey{}).(*starting)
	return !ok || start.state.CompareAndSwap(underWay, composed)
}

// FailedStart is the answer of a start that failed and then closed what it had
// opened. One that was asked to stop and closed it all was abandoned; any other
// keeps both failures.
func FailedStart(ctx context.Context, failure, closing error) error {
	if errors.Is(context.Cause(ctx), errAsked) && closing == nil {
		return ErrAbandoned
	}
	return errors.Join(failure, closing)
}
