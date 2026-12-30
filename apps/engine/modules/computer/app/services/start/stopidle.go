package start

import (
	"context"
)

// StopIdleCommand raises and confirms the lifecycle's Stop for a change of the
// authority which finds no tunnel running. The caller holds the reservation.
type StopIdleCommand struct{}

// StopIdleResult is its answer. Asked is false where nothing was asked: without
// the reservation, over an original stop or beside a tunnel that runs.
type StopIdleResult struct{ Asked, Confirmed bool }

// StopIdle takes the turn of a halt, so that no other stop begins between its
// Stop and the confirmation. Once begun it runs to its end.
func (s *Service) StopIdle(ctx context.Context, _ StopIdleCommand) (*StopIdleResult, error) {
	kept := context.WithoutCancel(ctx)
	result := &StopIdleResult{}
	if !s.deps.Reservation.Stands(kept) {
		return result, nil
	}
	s.turn.lock()
	defer s.turn.unlock()
	if !s.stopClear(kept) || s.deps.Tunnel.State().Running {
		return result, nil
	}
	result.Asked = true
	revision, err := s.deps.Lifecycle.BeginStop(kept)
	result.Confirmed = err == nil && s.deps.Lifecycle.ConfirmStop(kept, revision) == nil
	// It ends no session and no tunnel, so it never clears what a halt left.
	if !result.Confirmed {
		s.prove(false)
	}
	return result, nil
}
