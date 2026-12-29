package registry

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

type CancelCommand struct{ ID, TurnID string }

type CancelResult struct {
	Revision uint64
	// Ticket names this Cancel. It is bound to the task and its admission, and
	// dies with the process.
	Ticket string
}

// Cancel issues the ticket a Cancel needs before it touches the page. A newer ticket of the same task replaces the older one.
func (s *Service) Cancel(ctx context.Context, cmd CancelCommand) (*CancelResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if err := s.admitted(change{drained: true}); err != nil {
		return nil, err
	}
	if err := admission(s.state, cmd.ID, cmd.TurnID); err != nil {
		return nil, err
	}
	if err := s.pay(ctx, cmd.ID); err != nil && err != ErrUnavailable {
		return nil, err
	}
	for _, item := range s.debt[cmd.ID] {
		if item.Kind == registry.Cancellation {
			return nil, ErrUnavailable
		}
	}
	ticket, err := s.state.StartCancel(cmd.ID)
	if err != nil {
		return nil, err
	}
	name, err := s.parts.IDs.New()
	if err != nil {
		return nil, ErrUnavailable
	}
	s.tickets[cmd.ID] = issued{name, ticket}
	return &CancelResult{Revision: s.view().Revision, Ticket: name}, nil
}
