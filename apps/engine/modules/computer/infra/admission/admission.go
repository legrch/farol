// Package admission holds the production connector admission: a capacity-one
// semaphore that serializes one connector owner, and the connector's one task
// slot, which is never waited for.
package admission

import (
	"context"
	"errors"
)

// ErrNilContext reports an Enter with a nil context.
var ErrNilContext = errors.New("admission: nil context")

// Semaphore admits one holder at a time.
type Semaphore struct{ slot chan struct{} }

// New returns a Semaphore with capacity one.
func New() *Semaphore {
	return &Semaphore{slot: make(chan struct{}, 1)}
}

// Enter blocks until the caller holds the slot or ctx ends. A nil or
// already-ended context is refused without taking the slot. A caller whose
// context ended is never admitted, even when the slot became free at the same
// moment.
func (s *Semaphore) Enter(ctx context.Context) error {
	if ctx == nil {
		return ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return context.Cause(ctx)
	}
	select {
	case s.slot <- struct{}{}:
		if ctx.Err() != nil {
			<-s.slot
			return context.Cause(ctx)
		}
		return nil
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

// Leave releases the slot taken by one successful Enter. The caller must call
// it exactly once for each successful Enter; an unmatched Leave would release
// another caller's slot or block while the slot is free.
func (s *Semaphore) Leave() {
	<-s.slot
}
