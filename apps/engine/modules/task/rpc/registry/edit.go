package registry

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
)

var editing = altered[wire.TaskRegistryEdit]("TaskRegistryEdit")

// Edit renames or pins, one of the two.
func (s *Server) Edit(ctx context.Context, in *taskv1.RegistryEdit) (*taskv1.RegistryChange, error) {
	if (in.Label == nil) == (in.Pinned == nil) {
		return nil, errRequest
	}
	result, err := s.tasks.Edit(ctx, owner.EditCommand{ID: in.GetTaskId(), TurnID: in.GetTurnId(), Label: in.Label, Pinned: in.Pinned})
	if err != nil {
		return nil, err
	}
	return change(result.Change), nil
}
