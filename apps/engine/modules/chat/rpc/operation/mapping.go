package operation

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
)

// journal is the file a request means: an absent attempt is the shared one.
func journal(attempt *string) operation.Journal {
	return operation.Journal{Attempt: value(attempt)}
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

// Record spells a stored record as its file does. The prepared task and the deep
// tests answer with the same spelling.
func Record(r operation.Record) wire.ChatOperationRecord { return Shown(Message(r)) }

// Message is a stored record in the contract. Every stored time has a spelling,
// or the record was not read or saved.
func Message(r operation.Record) *chatv1.OperationRecord {
	created, _ := clock.Stamp(r.Created)
	updated, _ := clock.Stamp(r.Updated)
	out := &chatv1.OperationRecord{OperationId: r.ID, Kind: string(r.Kind), Phase: string(r.Phase), CreatedAt: created, UpdatedAt: updated}
	if held := r.Result; r.HasResult {
		out.Result = &chatv1.OperationResult{
			State: string(held.State), Code: optional(held.Code),
			DeltaCount: uint64(held.Deltas), ObservedCharacters: uint64(held.Characters),
			AttachmentCount: uint64(held.Attachments), TotalBytes: uint64(held.Bytes),
			StagingCleanup: optional(string(held.Cleanup)),
		}
	}
	return out
}

// Shown is a record as the wire spells it.
func Shown(r *chatv1.OperationRecord) wire.ChatOperationRecord {
	out := wire.ChatOperationRecord{OperationId: r.GetOperationId(), Kind: r.GetKind(), Phase: r.GetPhase(), CreatedAt: r.GetCreatedAt(), UpdatedAt: r.GetUpdatedAt()}
	if held := r.GetResult(); held != nil {
		out.Result = &wire.ChatOperationResult{
			State: held.GetState(), Code: held.Code,
			DeltaCount: envelope.Decimal(held.GetDeltaCount()), ObservedCharacters: envelope.Decimal(held.GetObservedCharacters()),
			AttachmentCount: envelope.Decimal(held.GetAttachmentCount()), TotalBytes: envelope.Decimal(held.GetTotalBytes()),
			StagingCleanup: held.StagingCleanup,
		}
	}
	return out
}
