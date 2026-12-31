package history

import (
	"context"
	"strings"

	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/history"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var reading = invocation.Call[wire.ChatHistoryKey, *chatv1.HistoryResult]{
	Request: "ChatHistoryKey", Response: "ChatHistoryResult", Ended: ended[wire.ChatHistoryKey],
}

// Result is the read of one retained result by its original key. The reply
// echoes that key; the reader qualifies it against the current authority.
func (s *Server) Result(ctx context.Context, in *chatv1.HistoryKey) (*chatv1.HistoryResult, error) {
	out, err := s.history.Read(ctx, app.ReadQuery{BackendGeneration: in.GetBackendGeneration(), OperationID: in.GetOperationId()})
	if err != nil {
		return nil, err
	}
	v := out.Result
	// The text is a stored file's bytes.
	return &chatv1.HistoryResult{Key: in, Binding: s.mapping.Binding(v.Binding), ConversationId: v.ProviderConversationID, UserTurnId: v.ProviderUserTurnID, ReplyId: v.ProviderReplyID, ResultId: v.ResultID,
		Evidence: s.mapping.Evidence(v.Evidence), Phase: v.Phase, Outcome: v.Outcome, Code: v.Code, Text: strings.ToValidUTF8(v.Text, "\uFFFD"), Complete: v.Complete, Acknowledged: v.Acknowledged}, nil
}
