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
	name, err := s.parts.IDs.New()
	if err != nil {
		return nil, ErrUnavailable
	}
	s.tickets[cmd.ID] = issued{name, ticket}
	return &CancelResult{Revision: s.state.Revision(), Ticket: name}, nil
}

type CancelledCommand struct {
	Ticket string
	Result registry.CancelResult
}

type CancelledResult struct{ Change }

// Cancelled writes what the page answered. A ticket is used up by the result it
// wrote; a result that was not saved may be reported again.
func (s *Service) Cancelled(ctx context.Context, cmd CancelledCommand) (*CancelledResult, error) {
	var id string
	next, err := s.apply(ctx, change{drained: true, transition: func(r registry.Registry) (registry.Registry, error) {
		for task, held := range s.tickets {
			if held.name == cmd.Ticket {
				id = task
				return r.FinishCancel(held.ticket, cmd.Result)
			}
		}
		return r, registry.ErrStale
	}, committed: func() { delete(s.tickets, id) }})
	if err != nil {
		return nil, err
	}
	return &CancelledResult{changed(next, id)}, nil
}
