package session

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/tests/support/retained"
)

func roundTripAttempt(v any, b session.Binding) ([]byte, error) {
	a, err := DecodeAttempt(v, b)
	if err != nil {
		return nil, err
	}
	return retained.Attempt(a), nil
}

func looseAttempt(value any) Attempt {
	f := members(value)
	return Attempt{
		OperationID: str(f["operationId"]), Binding: looseBinding(f["binding"]),
		Source: session.Source(str(f["source"])), SourceBoundary: str(f["sourceBoundary"]),
		Phase: Progress(str(f["phase"])), ConversationURL: optional(f["conversationUrl"]),
		TurnUserID: optional(f["turnUserId"]), TurnAssistantID: optional(f["turnAssistantId"]),
	}
}
