package read

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var discarding = invocation.Call[wire.ChatReadonlyDiscard, *chatv1.ReadDiscarded]{
	Request: "ChatReadonlyDiscard", Response: "Empty", Ended: ended[wire.ChatReadonlyDiscard],
}

// Discard gives a preview up.
func (s *Server) Discard(ctx context.Context, in *chatv1.ReadDiscard) (*chatv1.ReadDiscarded, error) {
	if _, err := named(ctx); err != nil {
		return nil, err
	}
	if _, err := s.reads.Discard(ctx, service.DiscardCommand{ID: in.GetOperationId()}); err != nil {
		return nil, err
	}
	return &chatv1.ReadDiscarded{}, nil
}
