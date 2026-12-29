package registry

// The context kept of a task's conversation is not the registry's. A launch
// asks once that it be recovered, each task then shows what was found, and it is
// removed only for a task that is gone. The close ends both at their waits and
// joins them.

import (
	"context"
	"errors"
)

// errContextsOpen: a recovery or a removal has not returned and may still write.
var errContextsOpen = errors.New("context_session_close_unconfirmed")

// contextWork is the recoveries and removals under way.
type contextWork struct {
	// held guards the fields below it.
	held    chan struct{}
	sealed  bool
	next    int
	running map[int]context.CancelFunc
	idle    chan struct{}
	// recovering is held by the one recovery: a later call answers after it.
	recovering chan struct{}
}

func newContextWork() *contextWork {
	return &contextWork{held: make(chan struct{}, 1), running: map[int]context.CancelFunc{},
		idle: make(chan struct{}), recovering: make(chan struct{}, 1)}
}

// enter begins one call, whose context the seal ends too. None begins after it.
func (w *contextWork) enter(ctx context.Context) (context.Context, func(), error) {
	w.held <- struct{}{}
	defer func() { <-w.held }()
	if w.sealed {
		return nil, nil, ErrUnavailable
	}
	ctx, cancel := context.WithCancel(ctx)
	w.next++
	id := w.next
	w.running[id] = cancel
	return ctx, func() {
		cancel()
		w.held <- struct{}{}
		defer func() { <-w.held }()
		delete(w.running, id)
		if w.sealed && len(w.running) == 0 {
			close(w.idle)
		}
	}, nil
}

func (w *contextWork) seal(ctx context.Context) error {
	w.held <- struct{}{}
	if !w.sealed {
		w.sealed = true
		for _, cancel := range w.running {
			cancel()
		}
		if len(w.running) == 0 {
			close(w.idle)
		}
	}
	<-w.held
	select {
	case <-w.idle:
		return nil
	case <-ctx.Done():
		return errContextsOpen
	}
}
