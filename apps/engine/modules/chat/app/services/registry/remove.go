package registry

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

type RemoveCommand struct {
	ID     string
	TurnID string
}

// RemoveResult has no task: it is gone.
type RemoveResult struct {
	Change
}

// Remove closes a task's tab and frees its place.
func (s *Service) Remove(ctx context.Context, cmd RemoveCommand) (*RemoveResult, error) {
	next, err := s.apply(ctx, change{
		transition: of(cmd.ID, cmd.TurnID, func(r conversation.Registry) (conversation.Registry, error) {
			return r.Close(cmd.ID)
		}),
		committed: func() { delete(s.tickets, cmd.ID) },
	})
	if err != nil {
		return nil, err
	}
	return &RemoveResult{changed(next, cmd.ID)}, nil
}
