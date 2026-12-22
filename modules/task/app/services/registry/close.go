package registry

import (
	"context"

	"github.com/legrch/farol/modules/task/domain/registry"
)

type CloseCommand struct{ ID string }

// CloseResult has no task: it is gone.
type CloseResult struct{ Change }

// Close removes a task and frees its place.
func (s *Service) Close(ctx context.Context, cmd CloseCommand) (*CloseResult, error) {
	next, err := s.apply(ctx, change{transition: func(r registry.Registry) (registry.Registry, error) {
		return r.Close(cmd.ID)
	}, committed: func() { delete(s.tickets, cmd.ID) }})
	if err != nil {
		return nil, err
	}
	return &CloseResult{changed(next, cmd.ID)}, nil
}
