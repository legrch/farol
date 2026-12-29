package publication

import "context"

// WithdrawingQuery asks whether a withdrawal is under way.
type WithdrawingQuery struct{}

// WithdrawingResult answers WithdrawingQuery.
type WithdrawingResult struct {
	Withdrawing bool
}

// Withdrawing reports whether a withdrawal stands: no admission may claim then.
// Inactive does not report it, so that an admission which has claimed settles.
func (s *Service) Withdrawing(_ context.Context, _ WithdrawingQuery) (*WithdrawingResult, error) {
	s.fence.Lock()
	defer s.fence.Unlock()
	return &WithdrawingResult{Withdrawing: s.activation.Withdrawing}, nil
}
