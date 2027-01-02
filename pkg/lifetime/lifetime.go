// Package lifetime is the context of one served application and its one ordered
// close.
package lifetime

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
)

// Step is one step of a lifetime's close.
type Step func() error

// Lifetime is the lifetime of one served application: its cancellable context
// and its one ordered close. The zero value owns no context to cancel.
type Lifetime struct {
	context context.Context
	cancel  context.CancelFunc
	closed  atomic.Bool
	once    sync.Once
	failure error
}

// NewLifetime opens a lifetime whose context ends with ctx or at its Cancel.
func NewLifetime(ctx context.Context) Lifetime {
	owned, cancel := context.WithCancel(ctx)
	return Lifetime{
		context: owned,
		cancel:  cancel,
	}
}

// Context is the context the application's owners run under.
func (l *Lifetime) Context() context.Context {
	if l.context == nil {
		return context.Background()
	}
	return l.context
}

// Cancel ends the context. It is a Step: the close order decides when.
func (l *Lifetime) Cancel() error {
	if l.cancel != nil {
		l.cancel()
	}
	return nil
}

// Close runs the steps once. The lifetime is closed from before the first one,
// so nothing is admitted while owners are released. A failed step never stops a
// later one, and the failures are joined in step order. A concurrent or later
// caller waits for the one run and receives its error.
func (l *Lifetime) Close(steps ...Step) error {
	l.once.Do(func() {
		l.closed.Store(true)
		var failures []error
		for _, step := range steps {
			failures = append(failures, step())
		}
		l.failure = errors.Join(failures...)
	})
	return l.failure
}

// Closed reports that Close has begun.
func (l *Lifetime) Closed() bool {
	return l.closed.Load()
}

// Owned is the step that releases an owner. A composition that failed part way
// never built the later ones, and there is nothing to release for them.
func Owned[T any](owner *T, release func(*T) error) Step {
	return func() error {
		if owner == nil {
			return nil
		}
		return release(owner)
	}
}
