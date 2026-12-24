package conversation

import (
	"context"

	conversationct "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// result is the read of one retained result by its original key. The reply
// echoes the requested key; the facade qualifies it against current authority.
func result(history History) envelope.Method {
	return envelope.Method{Handle: func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
		var in wire.ChatHistoryKey
		if !envelope.DecodeRead(request, "ChatHistoryKey", &in) {
			return envelope.InvalidRequest()
		}
		value, err := history.Read(ctx, conversationct.HistoryKey{BackendGeneration: in.BackendGeneration, OperationID: in.OperationId})
		if err != nil {
			return outcome("", nil, err)
		}
		return outcome("ChatHistoryResult", wire.ChatHistoryResult{Key: in, Binding: wireBinding(value.Binding), ConversationId: value.ConversationID, UserTurnId: value.UserTurnID, ReplyId: value.ReplyID, ResultId: value.ResultID, Evidence: wireEvidence(value.Evidence), Phase: value.Phase, Outcome: value.Outcome, Code: value.Code, Text: value.Text, Complete: value.Complete, Acknowledged: value.Acknowledged}, nil)
	}}
}
