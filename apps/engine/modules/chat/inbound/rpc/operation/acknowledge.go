package operation

import (
	"context"

	operationsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	"github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var acknowledging = invocation.Call[wire.ChatOperationKey, *chat.OperationRecord]{
	Response: "ChatOperationRecord",
	Ended:    ended[wire.ChatOperationKey],
}

// Acknowledge ends an operation whose retained result was delivered.
func (s *Server) Acknowledge(ctx context.Context, in *chat.OperationKey) (*chat.OperationRecord, error) {
	answer, err := s.operations.AcknowledgeOperation(ctx, operationsvc.AcknowledgeOperationCommand{ID: in.GetOperationId()})
	if err != nil {
		return nil, err
	}
	return Message(answer.Record), nil
}
