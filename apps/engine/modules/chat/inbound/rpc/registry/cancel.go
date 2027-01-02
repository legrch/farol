package registry

import (
	"context"

	registrysvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/registry"
	"github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var cancelling = invocation.Call[wire.TaskRegistryRef, *chat.RegistryTicket]{
	Response: "TaskRegistryTicket",
}

// Cancel issues the ticket a Cancel needs before it touches the page.
func (s *Server) Cancel(ctx context.Context, in *chat.RegistryRef) (*chat.RegistryTicket, error) {
	result, err := s.tasks.CancelTask(ctx, registrysvc.CancelTaskCommand{
		ID:     in.GetTaskId(),
		TurnID: in.GetTurnId(),
	})
	if err != nil {
		return nil, err
	}
	return &chat.RegistryTicket{
		Revision: result.Revision,
		Ticket:   result.Ticket,
	}, nil
}
