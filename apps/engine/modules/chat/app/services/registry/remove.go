package registry

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

type RemoveTaskCommand struct {
	ID     string
	TurnID string
}

// RemoveTaskResult has no task: it is gone.
type RemoveTaskResult struct {
	Change
}

// RemoveTask closes a task's tab and frees its place.
func (s *Service) RemoveTask(ctx context.Context, cmd RemoveTaskCommand) (*RemoveTaskResult, error) {
	next, err := s.apply(ctx, change{
		transition: of(cmd.ID, cmd.TurnID, func(r conversation.Registry) (conversation.Registry, error) {
			return r.Close(cmd.ID)
		}),
		committed: func() { delete(s.tickets, cmd.ID) },
	})
	if err != nil {
		return nil, err
	}
	return &RemoveTaskResult{changed(next, cmd.ID)}, nil
}
