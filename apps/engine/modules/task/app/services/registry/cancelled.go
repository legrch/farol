package registry

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

type CancelledCommand struct {
	Ticket string
	Result registry.CancelResult
}

type CancelledResult struct{ Change }

func (s *Service) Cancelled(ctx context.Context, cmd CancelledCommand) (*CancelledResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if err := s.admitted(change{drained: true}); err != nil {
		return nil, err
	}
	for id, held := range s.tickets {
		if held.name == cmd.Ticket {
			result, err := s.report(ctx, held.ticket, registry.Report{Kind: registry.Cancellation, Value: string(cmd.Result)})
			if err != nil {
				return nil, err
			}
			delete(s.tickets, id)
			return &CancelledResult{result}, nil
		}
	}
	return nil, registry.ErrStale
}
