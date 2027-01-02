package registry

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

type CancelledCommand struct {
	Ticket string
	Result turn.CancelResult
}

type CancelledResult struct {
	Change
}

// Cancelled writes what the page answered. A ticket is used up by the result it
// wrote; a result that was not saved may be reported again.
func (s *Service) Cancelled(ctx context.Context, cmd CancelledCommand) (*CancelledResult, error) {
	var id string
	next, err := s.apply(ctx, change{
		drained: true,
		transition: func(r conversation.Registry) (conversation.Registry, error) {
			for task, held := range s.tickets {
				if held.name == cmd.Ticket {
					id = task
					return r.FinishCancel(held.ticket, cmd.Result)
				}
			}
			return r, domain.ErrStale
		},
		committed: func() { delete(s.tickets, id) },
	})
	if err != nil {
		return nil, err
	}
	return &CancelledResult{changed(next, id)}, nil
}
