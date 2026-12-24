package operation

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/transport/desktop"
)

// journal is the file a request means: an absent attempt is the shared one.
func journal(attempt *string) operation.Journal {
	if attempt == nil {
		return operation.Journal{}
	}
	return operation.Journal{Attempt: *attempt}
}

func value(optional *string) string {
	if optional == nil {
		return ""
	}
	return *optional
}

func optional(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

// Record spells a stored record as its file does. Every stored time has such a
// spelling, or the record was not read or saved.
func Record(r operation.Record) wire.ChatOperationRecord {
	created, _ := clock.Stamp(r.Created)
	updated, _ := clock.Stamp(r.Updated)
	out := wire.ChatOperationRecord{
		OperationId: r.ID, Kind: string(r.Kind), Phase: string(r.Phase),
		CreatedAt: created, UpdatedAt: updated,
	}
	if held := r.Result; r.HasResult {
		out.Result = &wire.ChatOperationResult{
			State: string(held.State), Code: optional(held.Code),
			DeltaCount: desktop.Decimal(uint64(held.Deltas)), ObservedCharacters: desktop.Decimal(uint64(held.Characters)),
			AttachmentCount: desktop.Decimal(uint64(held.Attachments)), TotalBytes: desktop.Decimal(uint64(held.Bytes)),
			StagingCleanup: optional(string(held.Cleanup)),
		}
	}
	return out
}
