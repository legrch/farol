package turn

import "context"

// ObserveCommand asks one turn for its progress. DeadlineMillis bounds the look at
// its page, and is zero where there is no time for one; the steps of a Send have
// their own bounds.
type ObserveCommand struct {
	Handle         string
	DeadlineMillis uint64
}

type ObserveResult struct{}

// Observe takes the one next step of the turn: the Send of a queued one, or a look
// at the page of one that was sent. capability.ErrNoTime says that nothing was
// asked.
func (s *Service) Observe(ctx context.Context, cmd ObserveCommand) (*ObserveResult, error) {
	if err := s.parts.Turns.Observe(ctx, cmd.Handle, cmd.DeadlineMillis); err != nil {
		return nil, err
	}
	return &ObserveResult{}, nil
}
