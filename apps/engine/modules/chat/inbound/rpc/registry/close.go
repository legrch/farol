package registry

import (
	"context"

	registrysvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/registry"
	"github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

var closing = altered[wire.TaskRegistryRef]()

// Close removes a task's tab from the registry.
func (s *Server) Close(ctx context.Context, in *chat.RegistryRef) (*chat.RegistryChange, error) {
	result, err := s.tasks.RemoveTask(ctx, registrysvc.RemoveTaskCommand{
		ID:     in.GetTaskId(),
		TurnID: in.GetTurnId(),
	})
	if err != nil {
		return nil, err
	}
	return change(result.Change), nil
}
