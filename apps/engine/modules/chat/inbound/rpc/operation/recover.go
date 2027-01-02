package operation

import (
	"context"

	operationsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var recovering = invocation.Call[wire.ChatOperationRecover, *chatv1.OperationRecovered]{
	Response: "ChatOperationRecovered",
	Ended:    ended[wire.ChatOperationRecover],
}

// Recover is asked once, at the start of the app. It answers what waits for delivery and sends nothing.
func (s *Server) Recover(ctx context.Context, in *chatv1.OperationRecover) (*chatv1.OperationRecovered, error) {
	out := &chatv1.OperationRecovered{}
	answer, err := s.operations.RecoverOperations(ctx, operationsvc.RecoverOperationsCommand{
		Fresh:     in.GetFresh(),
		Partition: in.GetPartition(),
	})
	if err != nil {
		return nil, err
	}
	if answer.ObservationUnknown {
		out.ObservationUnknown = &answer.ObservationUnknown
	}
	if answer.Outstanding {
		out.Records = append(out.Records, Message(answer.Record))
	}
	return out, nil
}
