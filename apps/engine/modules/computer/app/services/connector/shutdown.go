package connector

import (
	"context"
	"errors"
)

type ShutdownCommand struct{}

// Shutdown cancels every lifetime before waiting for admission to any slot.
// Each settlement owns its own timeout, independent of the ending request.
func (s *Service[T]) Shutdown(context.Context, ShutdownCommand) error {
	for _, slot := range s.slots {
		s.lifetimes.Cancel(slot)
	}
	var failures []error
	for _, slot := range s.slots {
		failures = append(failures, s.lifetimes.Settle(slot))
	}
	s.log.Close()
	return errors.Join(failures...)
}
