package archive

import (
	"encoding/hex"

	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/archive"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func summary(value app.Summary) *chatv1.ArchiveSummary {
	return &chatv1.ArchiveSummary{Key: value.Key, Digest: hex.EncodeToString(value.Digest[:]), BackendGeneration: value.BackendGeneration, OperationId: value.OperationID,
		ResultId: value.ResultID, ConversationId: value.ConversationID, RecordedOutcome: value.RecordedOutcome, Bytes: uint32(value.Bytes)}
}

func summaryResult(value *chatv1.ArchiveSummary) wire.ChatArchiveSummary {
	return wire.ChatArchiveSummary{Key: value.GetKey(), Digest: value.GetDigest(), BackendGeneration: value.GetBackendGeneration(), OperationId: value.GetOperationId(),
		ResultId: value.GetResultId(), ConversationId: value.GetConversationId(), RecordedOutcome: value.GetRecordedOutcome(), Bytes: value.GetBytes()}
}
