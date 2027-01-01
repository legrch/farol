package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

// once runs the first of its callers. Every other waits for that one.
type once struct {
	gate gate.Lock
	done bool
}

func (o *once) do(run func()) {
	o.gate.Lock()
	defer o.gate.Unlock()
	if o.done {
		return
	}
	o.done = true
	run()
}

// opened runs open on the first call and answers every call the same. One that did
// not come back may have left anything.
func opened[T any](open func() (T, error)) func() (T, error) {
	var value T
	err, first := domain.ErrUnknown, &once{gate: gate.New()}
	return func() (T, error) {
		first.do(func() { value, err = open() })
		return value, err
	}
}

// underWay counts calls under the gate of the run, so that whether one is under
// way is known at once and not when a waiting goroutine runs.
type underWay struct {
	count int
	empty chan struct{} // closed as the last of them returns
}

func (u *underWay) add() {
	if u.count == 0 {
		u.empty = make(chan struct{})
	}
	u.count++
}

func (u *underWay) done() {
	u.count--
	if u.count == 0 {
		close(u.empty)
	}
}

// drained is closed once none is under way, which it is already where none is.
// It is asked for once no more are taken.
func (u *underWay) drained() <-chan struct{} {
	if u.empty == nil {
		u.empty = make(chan struct{})
		close(u.empty)
	}
	return u.empty
}

// await is true once done is closed. One already closed wins over an ended ctx.
func await(ctx context.Context, done <-chan struct{}) bool {
	if closed(done) {
		return true
	}
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return closed(done)
	}
}

func closed(done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	default:
		return false
	}
}
