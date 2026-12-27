package operation

import (
	"context"

	ledger "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var reading = invocation.Call[wire.ChatOperationRead, *chatv1.OperationFound]{
	Request: "ChatOperationRead", Response: "ChatOperationFound", Ended: ended[wire.ChatOperationRead],
	Result: func(out *chatv1.OperationFound) (any, error) {
		if out.GetRecord() == nil {
			return wire.ChatOperationFound{}, nil
		}
		held := Shown(out.GetRecord())
		return wire.ChatOperationFound{Record: &held}, nil
	},
}

// Read answers what a journal holds. It permits nothing.
func (s *Server) Read(ctx context.Context, in *chatv1.OperationRead) (*chatv1.OperationFound, error) {
	answer, err := s.ledger.Read(ctx, ledger.ReadQuery{Journal: journal(in.Attempt)})
	if err != nil || !answer.Found {
		return &chatv1.OperationFound{}, err
	}
	return &chatv1.OperationFound{Record: Message(answer.Record)}, nil
}
