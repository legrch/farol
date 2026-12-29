package registry

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
)

var opening = stated[wire.TaskRegistryOpen]("TaskRegistryOpen")

// Open takes the stored tasks into this run and answers the whole state.
func (s *Server) Open(ctx context.Context, in *taskv1.RegistryOpen) (*taskv1.RegistryState, error) {
	var cmd owner.OpenCommand
	for _, p := range in.GetPages() {
		page := registry.Page{ID: p.GetTaskId(), TurnID: p.GetTurnId(),
			Activity: registry.Activity(p.GetActivity()), Before: registry.Activity(p.GetBefore())}
		if p.Conversation != nil {
			url := p.Conversation.GetUrl()
			page.Conversation = &url
		}
		cmd.Pages = append(cmd.Pages, page)
	}
	result, err := s.tasks.Open(ctx, cmd)
	if err != nil {
		return nil, err
	}
	return state(result.State), nil
}
