package registry

import "context"

type CancelTaskCommand struct {
	ID     string
	TurnID string
}

type CancelTaskResult struct {
	Revision uint64
	// Ticket names this Cancel. It is bound to the task and its admission, and
	// dies with the process.
	Ticket string
}

// CancelTask issues the ticket a Cancel needs before it touches the page. It writes
// nothing. A newer ticket of the same task replaces the older one.
func (s *Service) CancelTask(_ context.Context, cmd CancelTaskCommand) (*CancelTaskResult, error) {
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
	return &CancelTaskResult{
		Revision: s.state.Revision(),
		Ticket:   name,
	}, nil
}
