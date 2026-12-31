package exchange

import (
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// Explicit consumer-owned value mapping. Private Chat structs never become wire
// definitions and no arbitrary method, URL, script or JSON invocation is accepted.
func toIdentity(v turn.Identity) wire.BrowserIdentity {
	return wire.BrowserIdentity{
		ProfileId:      v.ProfileID,
		OwnerId:        v.OwnerID,
		SessionId:      v.SessionID,
		TaskId:         v.TaskID,
		TurnId:         v.TurnID,
		OperationId:    v.OperationID,
		TurnGeneration: strconv.FormatUint(v.Generation, 10),
	}
}

func fromIdentity(v wire.BrowserIdentity) turn.Identity {
	return turn.Identity{
		ProfileID:   v.ProfileId,
		OwnerID:     v.OwnerId,
		SessionID:   v.SessionId,
		TaskID:      v.TaskId,
		TurnID:      v.TurnId,
		OperationID: v.OperationId,
		Generation:  number(v.TurnGeneration),
	}
}

func toLease(v turn.Reservation) wire.BrowserLease {
	return wire.BrowserLease{
		Identity:          toIdentity(v.Identity),
		BackendGeneration: v.BackendGeneration,
		SlotOrdinal:       uint32(v.Ordinal),
		SlotGeneration:    strconv.FormatUint(v.Generation, 10),
	}
}

func fromLease(v wire.BrowserLease) turn.Reservation {
	return turn.Reservation{
		Identity:          fromIdentity(v.Identity),
		BackendGeneration: v.BackendGeneration,
		Ordinal:           uint8(v.SlotOrdinal),
		Generation:        number(v.SlotGeneration),
	}
}

func toBinding(v turn.Binding) wire.BrowserBinding {
	return wire.BrowserBinding{
		ProviderState:      string(v.Document.ProviderState),
		Lease:              toLease(v.Reservation),
		ViewId:             v.Document.ViewID,
		ViewGeneration:     strconv.FormatUint(v.Document.ViewGeneration, 10),
		DocumentGeneration: strconv.FormatUint(v.Document.DocumentGeneration, 10),
		ConversationId:     v.Document.ConversationID,
	}
}

func fromBinding(v wire.BrowserBinding) turn.Binding {
	return turn.Binding{
		Reservation: fromLease(v.Lease),
		Document: turn.Document{
			ProviderState:      turn.ProviderState(v.ProviderState),
			ViewID:             v.ViewId,
			ViewGeneration:     number(v.ViewGeneration),
			DocumentGeneration: number(v.DocumentGeneration),
			ConversationID:     v.ConversationId,
		},
	}
}

// number reads a decimal the wire schema already validated: validate first.
func number(value string) uint64 {
	parsed, _ := strconv.ParseUint(value, 10, 64)
	return parsed
}
