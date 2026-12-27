package operation

import (
	"context"

	ledger "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var acknowledging = invocation.Call[wire.ChatOperationKey, *chatv1.OperationRecord]{
	Request: "ChatOperationKey", Response: "ChatOperationRecord", Ended: ended[wire.ChatOperationKey],
	Result: func(out *chatv1.OperationRecord) (any, error) { return Shown(out), nil },
}

// Acknowledge ends an operation whose retained result was delivered.
func (s *Server) Acknowledge(ctx context.Context, in *chatv1.OperationKey) (*chatv1.OperationRecord, error) {
	answer, err := s.ledger.Acknowledge(ctx, ledger.AcknowledgeCommand{Journal: journal(in.Attempt), ID: in.GetOperationId()})
	if err != nil {
		return nil, err
	}
	return Message(answer.Record), nil
}
