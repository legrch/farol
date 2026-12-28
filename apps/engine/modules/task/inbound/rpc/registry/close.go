package registry

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
)

var closing = altered[wire.TaskRegistryRef]("TaskRegistryRef")

// Close removes a task's tab from the registry.
func (s *Server) Close(ctx context.Context, in *taskv1.RegistryRef) (*taskv1.RegistryChange, error) {
	result, err := s.tasks.Remove(ctx, owner.RemoveCommand{ID: in.GetTaskId(), TurnID: in.GetTurnId()})
	if err != nil {
		return nil, err
	}
	return change(result.Change), nil
}
