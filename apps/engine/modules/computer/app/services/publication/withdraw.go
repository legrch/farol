package publication

import "context"

// WithdrawCommand withdraws the fence without a claim.
type WithdrawCommand struct{}

// WithdrawResult is the new fence revision.
type WithdrawResult struct {
	Fence uint64
}

// Withdraw withdraws the fence without a claim, for shutdown. An exhausted
// fence refuses and stays withdrawn.
func (s *Service) Withdraw(_ context.Context, _ WithdrawCommand) (*WithdrawResult, error) {
	fence, err := s.withdraw()
	if err != nil {
		return nil, err
	}
	return &WithdrawResult{Fence: fence}, nil
}
