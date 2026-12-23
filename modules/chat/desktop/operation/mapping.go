package operation

import (
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/chat/domain/operation"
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

// result takes over how an operation ended. The domain judges the values: a
// count past what it can hold is refused there, not clipped here.
func result(r wire.ChatOperationResult) operation.Result {
	return operation.Result{
		State: operation.State(r.State), Code: value(r.Code),
		Deltas: count(r.DeltaCount), Characters: count(r.ObservedCharacters),
		Attachments: count(r.AttachmentCount), Bytes: count(r.TotalBytes),
		Cleanup: operation.Cleanup(value(r.StagingCleanup)),
	}
}

// count reads a validated decimal. One too large for int64 becomes negative,
// which no record holds.
func count(decimal string) int64 { return int64(desktop.Uint(decimal)) }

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
