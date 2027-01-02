package archive

import (
	"encoding/hex"

	archivesvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/archive"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
)

func summary(value archivesvc.Summary) *chatv1.ArchiveSummary {
	return &chatv1.ArchiveSummary{
		Key:               value.Key,
		Digest:            hex.EncodeToString(value.Digest[:]),
		BackendGeneration: value.BackendGeneration,
		OperationId:       value.OperationID,
		ResultId:          value.ResultID,
		ConversationId:    value.ConversationID,
		RecordedOutcome:   value.RecordedOutcome,
		Bytes:             uint32(value.Bytes),
	}
}
