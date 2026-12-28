package registry

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

var cancelling = invocation.Call[wire.TaskRegistryRef, *taskv1.RegistryTicket]{
	Request: "TaskRegistryRef", Response: "TaskRegistryTicket", Ended: ended[wire.TaskRegistryRef],
	Result: func(out *taskv1.RegistryTicket) (any, error) {
		return wire.TaskRegistryTicket{Revision: envelope.Decimal(out.GetRevision()), Ticket: out.GetTicket()}, nil
	},
}

// Cancel issues the ticket a Cancel needs before it touches the page.
func (s *Server) Cancel(ctx context.Context, in *taskv1.RegistryRef) (*taskv1.RegistryTicket, error) {
	result, err := s.tasks.Cancel(ctx, owner.CancelCommand{ID: in.GetTaskId(), TurnID: in.GetTurnId()})
	if err != nil {
		return nil, err
	}
	return &taskv1.RegistryTicket{Revision: result.Revision, Ticket: result.Ticket}, nil
}
