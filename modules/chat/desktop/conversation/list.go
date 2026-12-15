package conversation

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// list is the paged read of retained results. The request selects only an
// offset; no operation identity, profile or owner reaches the facade.
func list(history History) desktop.Method {
	return desktop.Method{Handle: func(ctx context.Context, request desktop.Request) (*desktop.Outcome, error) {
		var in wire.ChatHistoryListRequest
		if !desktop.DecodeRead(request, "ChatHistoryListRequest", &in) {
			return desktop.InvalidRequest()
		}
		page, err := history.List(ctx, in.Offset)
		if err != nil {
			return outcome("", nil, err)
		}
		out := wire.ChatHistoryPage{Offset: page.Offset, Total: page.Total, Entries: make([]wire.ChatHistorySummary, 0, len(page.Entries))}
		for _, entry := range page.Entries {
			out.Entries = append(out.Entries, wire.ChatHistorySummary{Key: wire.ChatHistoryKey{BackendGeneration: entry.Key.BackendGeneration, OperationId: entry.Key.OperationID}, Binding: wireBinding(entry.Binding), ResultId: entry.ResultID, ConversationId: entry.ConversationID})
		}
		return outcome("ChatHistoryPage", out, nil)
	}}
}
