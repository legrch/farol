package registry

import (
	"context"

	registrysvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

var opening = stated[wire.TaskRegistryOpen]()

// Open takes the stored tasks into this run and answers the whole state.
func (s *Server) Open(ctx context.Context, in *chatv1.RegistryOpen) (*chatv1.RegistryState, error) {
	var cmd registrysvc.OpenRegistryCommand
	for _, item := range in.GetCancellations() {
		cmd.Cancellations = append(cmd.Cancellations, turn.Cancellation{
			TaskID: item.GetTaskId(),
			TurnID: item.GetTurnId(),
			Result: turn.CancelResult(item.GetResult()),
		})
	}
	result, err := s.tasks.OpenRegistry(ctx, cmd)
	if err != nil {
		return nil, err
	}
	return state(result.State), nil
}
