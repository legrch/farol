package admission

import (
	"context"
)

// Enter blocks until the caller holds the slot or ctx ends. A nil or
// already-ended context is refused without taking the slot. A caller whose
// context ended is never admitted, even when the slot became free at the same
// moment.
func (s *Capability) Enter(ctx context.Context) error {
	if ctx == nil {
		return errNilContext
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
