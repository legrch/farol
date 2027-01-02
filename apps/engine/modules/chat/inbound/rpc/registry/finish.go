package registry

import (
	"context"

	registrysvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

var finishing = altered[wire.TaskRegistryCancelled]()

// Cancelled writes what the page answered to a Cancel.
func (s *Server) Cancelled(ctx context.Context, in *chatv1.RegistryCancelled) (*chatv1.RegistryChange, error) {
	result, err := s.tasks.RecordCancellation(ctx, registrysvc.RecordCancellationCommand{
		Ticket: in.GetTicket(),
		Result: turn.CancelResult(in.GetResult()),
	})
	if err != nil {
		return nil, err
	}
	return change(result.Change), nil
}
