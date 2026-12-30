package connector

import "context"

// ReleaseCommand ends liveness and keeps the participant.
type ReleaseCommand struct{}

// ReleaseResult is empty: an error is the only other answer.
type ReleaseResult struct{}

// Release ends this owner's liveness FIRST and keeps its known participant
// live in the journal for a later owner of the same connector generation, which
// must Resume it through its own host guard. It writes nothing. Without a known
// publication or resume readback it refuses, and the caller must Withdraw.
func (s *Service) Release(ctx context.Context, _ ReleaseCommand) (*ReleaseResult, error) {
	if s == nil || ctx == nil {
		return nil, failure()
	}
	s.gate.Lock()
	defer s.gate.Unlock()
	if s.phase == withdrawn || !s.publicationConfirmed || ctx.Err() != nil {
		return nil, failure()
	}
	s.phase = withdrawn
	return &ReleaseResult{}, nil
}
