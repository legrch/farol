package turn

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

var creating = invocation.Call[wire.ChatCreate, *chatv1.TurnHandle]{
	Response: "ChatHandle",
}

// Create admits one turn.
func (s *Server) Create(ctx context.Context, in *chatv1.TurnCreate) (*chatv1.TurnHandle, error) {
	operation := invocation.Operation(ctx)
	if !envelope.ValidID(operation) {
		return nil, capabilityport.ErrOperationRefused
	}
	out, err := s.turns.CreateTurn(ctx, turnsvc.CreateTurnCommand{
		OperationID: operation,
		SessionID:   in.GetSessionId(),
		Previous:    in.PreviousHandle,
		Prompt:      in.GetPrompt(),
		Required:    controls(in.GetRequired()),
		Selection:   chosen(in.GetSelection()),
		Resolution:  resolution(in.GetResolution()),
	})
	if err != nil {
		return nil, err
	}
	return handle(out.Handle, out.Binding), nil
}
