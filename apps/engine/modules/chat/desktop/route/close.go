package route

import (
	"context"
	"errors"
	"sync"
	"time"

	owner "github.com/legrch/farol/apps/engine/modules/chat/app/services/route"
	"github.com/legrch/farol/transport/desktop"
)

// closeWait bounds each step of the close. Every port call of the turn service
// is bounded, and a Stop that is out ends with the close, so a turn in flight
// ends well inside it unless a write does not return.
const closeWait = 30 * time.Second

// ErrOpen: something of the turns has not ended and may still write. They take
// no new work and are not proven closed.
var ErrOpen = errors.New("route_turn_close_unconfirmed")

// Seal refuses further mutations, closes the turn service and waits for the
// handlers admitted before and for every task call, also one past its bound. It
// is nil only when nothing of the turns can write any more, and then the
// desktop's poll no longer waits. A launch without a service has nothing to
// close. It is safe to repeat.
func (t *Turns) Seal(ctx context.Context) error {
	if t == nil || t.service == nil {
		return nil
	}
	ctx, stop := context.WithTimeout(ctx, t.closeWait)
	defer stop()
	handled := t.admitted.close()
	if err := t.confirm(ctx); err != nil {
		return err
	}
	select {
	case <-handled:
	case <-ctx.Done():
		return ErrOpen
	}
	// What an admitted handler started after the service closed.
	if err := t.confirm(ctx); err != nil {
		return err
	}
	if t.tasks.Wait(ctx) != nil {
		return ErrOpen
	}
	t.queue.quiesce()
	return nil
}

// confirm closes the service and is nil only when the close is confirmed.
func (t *Turns) confirm(ctx context.Context) error {
	result, err := t.service.Close(ctx, owner.CloseCommand{})
	if err != nil {
		return err
	}
	if !result.Confirmed {
		return ErrOpen
	}
	return nil
}

// Closing is the step that seals the turns and then runs next, which gives up
// what they write to. Both are bounded, so neither can hang the close; a bound
// that passes fails it.
func (t *Turns) Closing(next desktop.Step) desktop.Step {
	wait := closeWait
	if t != nil {
		wait = t.closeWait
	}
	return func() error {
		sealed := t.Seal(context.Background())
		return errors.Join(sealed, bounded(wait, next))
	}
}

// bounded runs step and waits for it no longer than wait. One that takes longer
// finishes on its own.
func bounded(wait time.Duration, step desktop.Step) error {
	done := make(chan error, 1)
	go func() { done <- step() }()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case err := <-done:
		return err
	case <-timer.C:
		return ErrOpen
	}
}

// barrier admits the handlers of the mutations until the close begins, and lets
// the close wait for those it admitted.
type barrier struct {
	mu      sync.Mutex
	shut    bool
	running int
	// idle is closed once the barrier is shut and no handler runs.
	idle chan struct{}
}

func (b *barrier) enter() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.shut {
		return false
	}
	b.running++
	return true
}

func (b *barrier) leave() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.running--
	if b.shut && b.running == 0 {
		close(b.idle)
	}
}

// close shuts the barrier and answers what is closed when it is idle.
func (b *barrier) close() <-chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.shut {
		b.shut, b.idle = true, make(chan struct{})
		if b.running == 0 {
			close(b.idle)
		}
	}
	return b.idle
}
