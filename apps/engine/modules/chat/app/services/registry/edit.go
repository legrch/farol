package registry

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

// EditTaskCommand is one edit of the owner's: a new label or a new pin.
type EditTaskCommand struct {
	ID     string
	TurnID string
	Label  *string
	Pinned *bool
}

type EditTaskResult struct {
	Change
}

// EditTask renames or pins a task. A pin can reorder the tasks, which only a read of
// the whole state shows.
func (s *Service) EditTask(ctx context.Context, cmd EditTaskCommand) (*EditTaskResult, error) {
	next, err := s.apply(ctx, change{transition: of(cmd.ID, cmd.TurnID, func(r conversation.Registry) (conversation.Registry, error) {
		switch {
		case cmd.Label != nil && cmd.Pinned == nil:
			return r.Rename(cmd.ID, *cmd.Label)
		case cmd.Label == nil && cmd.Pinned != nil:
			return r.Pin(cmd.ID, *cmd.Pinned)
		}
		return r, domain.ErrConversationValue
	})})
	if err != nil {
		return nil, err
	}
	return &EditTaskResult{changed(next, cmd.ID)}, nil
}
