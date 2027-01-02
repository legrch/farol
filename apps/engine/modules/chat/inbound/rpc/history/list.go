package history

import (
	"context"

	historysvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/history"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var listing = invocation.Call[wire.ChatHistoryListRequest, *chatv1.HistoryPage]{
	Response: "ChatHistoryPage",
}

// List is the paged read of the retained results. The request selects only an
// offset: no operation, profile or owner reaches the reader.
func (s *Server) List(ctx context.Context, in *chatv1.HistoryListRequest) (*chatv1.HistoryPage, error) {
	page, err := s.history.ListAnswers(ctx, historysvc.ListAnswersQuery{Offset: in.GetOffset()})
	if err != nil {
		return nil, err
	}
	out := &chatv1.HistoryPage{
		Offset: page.Offset,
		Total:  page.Total,
	}
	for _, entry := range page.Entries {
		key := &chatv1.HistoryKey{
			BackendGeneration: entry.Binding.BackendGeneration,
			OperationId:       entry.Binding.OperationID,
		}
		out.Entries = append(out.Entries, &chatv1.HistorySummary{
			Key:            key,
			Binding:        s.mapping.Binding(entry.Binding),
			ResultId:       entry.ResultID,
			ConversationId: entry.ProviderConversationID,
		})
	}
	return out, nil
}
