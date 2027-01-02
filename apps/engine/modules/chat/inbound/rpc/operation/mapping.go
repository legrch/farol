package operation

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	"github.com/legrch/farol/pkg/clock"
)

func optional(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

// Message is a stored record in the contract, spelled as its file does. The
// prepared task answers with it too. Every stored time has a
// spelling, or the record was not read or saved.
func Message(r operation.Record) *chatv1.OperationRecord {
	created, _ := clock.Stamp(r.Created)
	updated, _ := clock.Stamp(r.Updated)
	out := &chatv1.OperationRecord{
		OperationId: r.ID,
		Kind:        string(r.Kind),
		Phase:       string(r.Phase),
		CreatedAt:   created,
		UpdatedAt:   updated,
	}
	if held := r.Result; r.HasResult {
		out.Result = &chatv1.OperationResult{
			State:              string(held.State),
			Code:               optional(held.Code),
			DeltaCount:         uint64(held.Deltas),
			ObservedCharacters: uint64(held.Characters),
			AttachmentCount:    uint64(held.Attachments),
			TotalBytes:         uint64(held.Bytes),
			StagingCleanup:     optional(string(held.Cleanup)),
		}
	}
	return out
}
