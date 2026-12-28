package registry

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
)

var finishing = altered[wire.TaskRegistryCancelled]("TaskRegistryCancelled")

// Cancelled writes what the page answered to a Cancel.
func (s *Server) Cancelled(ctx context.Context, in *taskv1.RegistryCancelled) (*taskv1.RegistryChange, error) {
	result, err := s.tasks.Cancelled(ctx, owner.CancelledCommand{Ticket: in.GetTicket(), Result: registry.CancelResult(in.GetResult())})
	if err != nil {
		return nil, err
	}
	return change(result.Change), nil
}
