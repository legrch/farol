package connector

import "context"

// WithdrawCommand revokes the participant.
type WithdrawCommand struct{}

// WithdrawResult is empty: an error is the only other answer.
type WithdrawResult struct{}

// Withdraw makes liveness negative FIRST, then publishes revocation outside the
// gate. It attempts persistence once even if admission is still pending. A late
// admission commit cannot reopen this owner; root must reconcile its retained
// journal separately without replaying Publish or this withdrawal.
func (s *Service) Withdraw(ctx context.Context, _ WithdrawCommand) (*WithdrawResult, error) {
	if s == nil {
		return nil, failure()
	}
	s.gate.Lock()
	if s.phase == withdrawn {
		s.gate.Unlock()
		return nil, failure()
	}
	s.phase = withdrawn
	id := s.binding.ParticipantID
	s.gate.Unlock()
	if err := s.journal.WithdrawConnector(ctx, id); err != nil {
		return nil, classify(err)
	}
	s.gate.Lock()
	s.withdrawalConfirmed = s.publicationConfirmed && ctx != nil && ctx.Err() == nil
	s.gate.Unlock()
	return &WithdrawResult{}, nil
}
