package connector

import (
	"context"
)

// ConfirmOwnerStopCommand records the acknowledged owner stop.
type ConfirmOwnerStopCommand struct{}

// ConfirmOwnerStopResult is empty: an error is the only other answer.
type ConfirmOwnerStopResult struct{}

// ConfirmOwnerStop is for trusted root after the original endpoint close and
// withdrawal have both acknowledged. It cannot activate or republish this owner.
func (s *Service) ConfirmOwnerStop(ctx context.Context, _ ConfirmOwnerStopCommand) (*ConfirmOwnerStopResult, error) {
	if s == nil || ctx == nil || ctx.Err() != nil {
		return nil, failure()
	}
	s.gate.Lock()
	defer s.gate.Unlock()
	if ctx.Err() != nil || s.phase != withdrawn || !s.withdrawalConfirmed {
		return nil, failure()
	}
	s.ownerStopConfirmed = true
	return &ConfirmOwnerStopResult{}, nil
}
