package start

import (
	"context"
)

// StopIdle raises and confirms the lifecycle's Stop for a change of the authority
// which finds no tunnel running. asked is false where nothing was asked: without
// the reservation, over an original stop or beside a tunnel that runs. It takes
// the turn of a halt, so that no other stop begins between its Stop and the
// confirmation. Once begun it runs to its end.
func (s *Capability) StopIdle(ctx context.Context) (asked bool, err error) {
	kept := context.WithoutCancel(ctx)
	if !s.deps.Reservation.Stands(kept) {
		return false, nil
	}
	s.turn.Lock()
	defer s.turn.Unlock()
	if !s.stopClear(kept) || s.deps.Tunnel.State().Running {
		return false, nil
	}
	revision, failed := s.deps.Lifecycle.BeginStop(kept)
	// It ends no session and no tunnel, so it never clears what a halt left.
	if failed != nil || s.deps.Lifecycle.ConfirmStop(kept, revision) != nil {
		s.prove(false)
		return true, errStopUnconfirmed
	}
	return true, nil
}
