package fake

import (
	"context"
	"errors"
	"sync"
)

// ErrNilContext reports an Admission.Enter with a nil context.
var ErrNilContext = errors.New("fake: nil context")

// Admission is an instrumented capacity-one admission. Like the production
// semaphore it admits one holder at a time and refuses a nil or ended
// context, including one that ends while waiting. It counts admitted Enters
// and Leaves, reports how many callers wait, and lets a test hold the slot
// itself (Hold, Release) so that an Enter blocks until the test releases it.
// Safe for concurrent use.
type Admission struct {
	slot    chan struct{}
	mu      sync.Mutex
	enters  int
	leaves  int
	waiting int
	changed chan struct{} // closed and replaced whenever waiting changes
}

// NewAdmission returns a free Admission.
func NewAdmission() *Admission {
	return &Admission{
		slot:    make(chan struct{}, 1),
		changed: make(chan struct{}),
	}
}

// Enter blocks until the caller holds the slot or ctx ends.
func (a *Admission) Enter(ctx context.Context) error {
	if ctx == nil {
		return ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	a.wait(1)
	defer a.wait(-1)
	select {
	case a.slot <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-a.slot
			return err
		}
		a.mu.Lock()
		a.enters++
		a.mu.Unlock()
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Leave releases the slot of one admitted Enter.
func (a *Admission) Leave() {
	a.mu.Lock()
	a.leaves++
	a.mu.Unlock()
	<-a.slot
}

// Hold takes the slot for the test, blocking until it is free. It is not
// counted as an Enter.
func (a *Admission) Hold() {
	a.slot <- struct{}{}
}

// Release frees the slot Hold took. It is not counted as a Leave.
func (a *Admission) Release() {
	<-a.slot
}

// Counts reports the admitted Enters and the Leaves so far.
func (a *Admission) Counts() (enters, leaves int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.enters, a.leaves
}

// Waiting reports how many callers are inside Enter.
func (a *Admission) Waiting() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.waiting
}

// AwaitWaiting blocks until exactly n callers are inside Enter or ctx ends.
func (a *Admission) AwaitWaiting(ctx context.Context, n int) error {
	for {
		a.mu.Lock()
		waiting, changed := a.waiting, a.changed
		a.mu.Unlock()
		if waiting == n {
			return nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (a *Admission) wait(delta int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.waiting += delta
	close(a.changed)
	a.changed = make(chan struct{})
}
