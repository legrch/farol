package operation

import (
	"context"

	ledger "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var recovering = invocation.Call[wire.ChatOperationRecover, *chatv1.OperationRecovered]{
	Request: "ChatOperationRecover", Response: "ChatOperationRecovered", Ended: ended[wire.ChatOperationRecover],
	Result: func(out *chatv1.OperationRecovered) (any, error) {
		records := make([]wire.ChatOperationRecord, len(out.GetRecords()))
		for i, each := range out.GetRecords() {
			records[i] = Shown(each)
		}
		return wire.ChatOperationRecovered{Records: records}, nil
	},
}

// Recover is asked once for the shared journal and once for the deep tests at
// the start of the app. It answers what waits for delivery and sends nothing.
func (s *Server) Recover(ctx context.Context, in *chatv1.OperationRecover) (*chatv1.OperationRecovered, error) {
	out := &chatv1.OperationRecovered{}
	if in.GetDeep() {
		answer, err := s.ledger.RecoverDeep(ctx, ledger.RecoverDeepCommand{})
		if err != nil {
			return nil, err
		}
		for _, each := range answer.Outstanding {
			out.Records = append(out.Records, Message(each))
		}
		return out, nil
	}
	answer, err := s.ledger.Recover(ctx, ledger.RecoverCommand{Fresh: in.GetFresh()})
	if err != nil {
		return nil, err
	}
	if answer.Outstanding {
		out.Records = append(out.Records, Message(answer.Record))
	}
	return out, nil
}
