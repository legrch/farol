package operation

import (
	"context"

	"github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var reading = invocation.Call[wire.ChatOperationRead, *chat.OperationFound]{
	Response: "ChatOperationFound",
	Ended:    ended[wire.ChatOperationRead],
}

// Read answers what the journal holds. It permits nothing.
func (s *Server) Read(ctx context.Context, _ *chat.OperationRead) (*chat.OperationFound, error) {
	answer, err := s.operations.ReadOperation(ctx)
	if err != nil || !answer.Found {
		return &chat.OperationFound{}, err
	}
	return &chat.OperationFound{Record: Message(answer.Record)}, nil
}
