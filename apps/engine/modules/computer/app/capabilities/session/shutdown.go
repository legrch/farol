package session

import (
	"context"
	"errors"
)

// Shutdown cancels the lifetime FIRST, so negative liveness precedes even
// waiting for another effect, then waits for the admission, closes the slot
// and attempts one revocation of a retained participant. A backend lifetime
// never hands its participant to the next one. An earlier unacknowledged
// revocation is reported, never retried.
func (s *Capability[A]) Shutdown(ctx context.Context) error {
	s.cancel.CancelLifetime()
	if err := s.enter(ctx); err != nil {
		return err
	}
	defer s.admission.Leave()
	err := s.closeSlot(ctx, "", false)
	if r := s.retained; r != nil {
		if r.revokeErr == nil {
			r.revokeErr = s.gate.HoldWithdrawal(ctx, func(own context.Context) error {
				return s.root.WithdrawConnector(own, r.Seal.ParticipantID)
			})
			if r.revokeErr == nil {
				s.retained = nil
			}
		}
		err = errors.Join(err, r.revokeErr)
	}
	return err
}
