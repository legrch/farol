package start

import "context"

// WithdrawCommand ends the waiting of what is under way: a Quit, or the owner's
// Stop.
type WithdrawCommand struct{}

// WithdrawResult closes Settled once nothing is under way.
type WithdrawResult struct{ Settled <-chan struct{} }

// Withdraw cancels what is under way: a start, a recovery or the record of an
// unknown transport. It sends nothing itself: whoever withdraws stops the
// connector afterwards, and until then a tunnel still running refuses a plain
// start.
func (s *Service) Withdraw(context.Context, WithdrawCommand) (*WithdrawResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	if s.running == nil {
		settled := make(chan struct{})
		close(settled)
		return &WithdrawResult{Settled: settled}, nil
	}
	s.running.cancel()
	return &WithdrawResult{Settled: s.running.done}, nil
}
