package session

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

func roundTripCheckpoint(v any, b session.Binding) ([]byte, error) {
	e, err := DecodeCheckpoint(v, b, contentBudget)
	if err != nil {
		return nil, err
	}
	return EncodeCheckpoint(e, contentBudget)
}

func looseEnvelope(t *testing.T, value any) session.Envelope {
	t.Helper()
	f := members(value)
	p := members(f["provider"])
	created, _ := f["createdAt"].(float64)
	return session.Envelope{
		SchemaVersion: 1, CheckpointID: str(f["checkpointId"]), OperationID: str(f["operationId"]),
		ProviderOperationID: str(f["providerOperationId"]), Binding: looseBinding(f["binding"]),
		Epoch: number(f["epoch"]), Source: session.Source(str(f["source"])),
		SourceBoundary: str(f["sourceBoundary"]), SourceCursor: str(f["sourceCursor"]),
		ParentCheckpointID: optional(f["parentCheckpointId"]),
		Provider:           session.Provider{ProfileID: str(p["profileId"]), ModelID: str(p["modelId"]), Mode: str(p["mode"])},
		CreatedAt:          created, Content: looseContent(t, f["content"]),
	}
}
