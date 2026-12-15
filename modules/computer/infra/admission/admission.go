// Package admission holds the production connector admission: a capacity-one
// semaphore that serializes one connector owner.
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
func New() *Semaphore { return &Semaphore{slot: make(chan struct{}, 1)} }

// Enter blocks until the caller holds the slot or ctx ends. A nil or
// already-ended context is refused without taking the slot.
func (s *Semaphore) Enter(ctx context.Context) error {
	if ctx == nil {
		return ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return context.Cause(ctx)
	}
	select {
	case s.slot <- struct{}{}:
		return nil
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

// Leave releases the slot taken by one successful Enter. Leave without a
// successful Enter blocks.
func (s *Semaphore) Leave() { <-s.slot }
