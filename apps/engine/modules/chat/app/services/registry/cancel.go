package registry

import "context"

type CancelCommand struct {
	ID     string
	TurnID string
}

type CancelResult struct {
	Revision uint64
	// Ticket names this Cancel. It is bound to the task and its admission, and
	// dies with the process.
	Ticket string
}

// Cancel issues the ticket a Cancel needs before it touches the page. It writes
// nothing. A newer ticket of the same task replaces the older one.
func (s *Service) Cancel(_ context.Context, cmd CancelCommand) (*CancelResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if err := s.admitted(change{drained: true}); err != nil {
		return nil, err
	}
	if err := admission(s.state, cmd.ID, cmd.TurnID); err != nil {
		return nil, err
	}
	ticket, err := s.state.StartCancel(cmd.ID)
	if err != nil {
		return nil, err
	}
	name, err := s.parts.IDs.NewID()
	if err != nil {
		return nil, ErrUnavailable
	}
	s.tickets[cmd.ID] = issued{name, ticket}
	return &CancelResult{
		Revision: s.state.Revision(),
		Ticket:   name,
	}, nil
}
