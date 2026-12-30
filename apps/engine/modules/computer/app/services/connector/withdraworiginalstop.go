package connector

import "context"

// WithdrawOriginalStopCommand names the original C7 parent that consumes the
// participant.
type WithdrawOriginalStopCommand struct{ ParentID string }

// WithdrawOriginalStopResult is empty: an error is the only other answer.
type WithdrawOriginalStopResult struct{}

// WithdrawOriginalStop consumes the existing connector participant exactly
// once under its original C7 parent. Ordinary connector withdrawal is not a
// fallback after C7 fences the current approval gate.
func (s *Service) WithdrawOriginalStop(ctx context.Context, cmd WithdrawOriginalStopCommand) (*WithdrawOriginalStopResult, error) {
	if s == nil || cmd.ParentID == "" {
		return nil, failure()
	}
	s.gate.Lock()
	if s.phase == withdrawn || ctx == nil || ctx.Err() != nil {
		s.gate.Unlock()
		return nil, failure()
	}
	s.phase = withdrawn
	id := s.binding.ParticipantID
	s.gate.Unlock()
	if err := s.journal.WithdrawConnectorForStop(ctx, cmd.ParentID, id); err != nil {
		return nil, classify(err)
	}
	s.gate.Lock()
	s.withdrawalConfirmed = s.publicationConfirmed && ctx.Err() == nil
	s.gate.Unlock()
	return &WithdrawOriginalStopResult{}, nil
}
