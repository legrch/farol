package registry

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/chat/app/services/registry"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var cancelling = invocation.Call[wire.TaskRegistryRef, *chatv1.RegistryTicket]{
	Request: "TaskRegistryRef", Response: "TaskRegistryTicket", Ended: ended[wire.TaskRegistryRef],
}

// Cancel issues the ticket a Cancel needs before it touches the page.
func (s *Server) Cancel(ctx context.Context, in *chatv1.RegistryRef) (*chatv1.RegistryTicket, error) {
	result, err := s.tasks.Cancel(ctx, owner.CancelCommand{ID: in.GetTaskId(), TurnID: in.GetTurnId()})
	if err != nil {
		return nil, err
	}
	return &chatv1.RegistryTicket{Revision: result.Revision, Ticket: result.Ticket}, nil
}
