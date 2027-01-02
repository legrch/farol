package read

import (
	"context"

	readsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	"github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var discarding = invocation.Call[wire.ChatReadonlyDiscard, *chat.ReadDiscarded]{
	Response: "ChatReadonlyDiscarded",
}

// Discard gives a preview up.
func (s *Server) Discard(ctx context.Context, in *chat.ReadDiscard) (*chat.ReadDiscarded, error) {
	if _, err := named(ctx); err != nil {
		return nil, err
	}
	out, err := s.reads.DiscardPreview(ctx, readsvc.DiscardPreviewCommand{ID: in.GetOperationId()})
	if err != nil {
		return nil, err
	}
	answer := &chat.ReadDiscarded{
		OperationId: out.ID,
		Next:        out.Next,
	}
	if out.Code != "" {
		answer.Code = &out.Code
	}
	return answer, nil
}
