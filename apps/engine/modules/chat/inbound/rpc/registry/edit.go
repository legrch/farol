package registry

import (
	"context"

	registrysvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/registry"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

var editing = altered[wire.TaskRegistryEdit]()

// Edit renames or pins, one of the two.
func (s *Server) Edit(ctx context.Context, in *chatv1.RegistryEdit) (*chatv1.RegistryChange, error) {
	if (in.Label == nil) == (in.Pinned == nil) {
		return nil, errRequest
	}
	result, err := s.tasks.EditTask(ctx, registrysvc.EditTaskCommand{
		ID:     in.GetTaskId(),
		TurnID: in.GetTurnId(),
		Label:  in.Label,
		Pinned: in.Pinned,
	})
	if err != nil {
		return nil, err
	}
	return change(result.Change), nil
}
