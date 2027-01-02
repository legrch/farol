package connector

import (
	"context"
	"errors"
)

type ShutdownCommand struct{}

type ShutdownResult struct{}

// Shutdown cancels every lifetime before waiting for admission to any slot.
// Each settlement owns its own timeout, independent of the ending request.
func (s *Service) Shutdown(context.Context, ShutdownCommand) (*ShutdownResult, error) {
	for _, cancel := range s.cancel {
		cancel()
	}
	var failures []error
	for _, settle := range s.settle {
		failures = append(failures, settle())
	}
	s.closeLog()
	return &ShutdownResult{}, errors.Join(failures...)
}
