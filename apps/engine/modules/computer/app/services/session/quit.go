package session

import (
	"context"
	"errors"
)

// ShutdownCommand ends the backend lifetime's slot.
type ShutdownCommand struct{}

// ShutdownResult reports a clean shutdown.
type ShutdownResult struct{}

// Shutdown cancels the lifetime FIRST, so negative liveness precedes even
// waiting for another effect, then waits for the admission, closes the slot
// and attempts one revocation of a retained participant. A backend lifetime
// never hands its participant to the next one. An earlier unacknowledged
// revocation is reported, never retried.
func (s *Service[A]) Shutdown(ctx context.Context, _ ShutdownCommand) (*ShutdownResult, error) {
	s.cancel()
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.admission.Leave()
	err := s.closeSlot(ctx, "", false)
	if r := s.retained; r != nil {
		if r.revokeErr == nil {
			if r.revokeErr = s.root.WithdrawConnector(ctx, r.Seal.ParticipantID); r.revokeErr == nil {
				s.retained = nil
			}
		}
		err = errors.Join(err, r.revokeErr)
	}
	if err != nil {
		return nil, err
	}
	return &ShutdownResult{}, nil
}
