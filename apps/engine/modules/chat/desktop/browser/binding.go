package browser

import (
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// Explicit consumer-owned value mapping. Private Chat structs never become wire
// definitions and no arbitrary method, URL, script or JSON invocation is accepted.
func toIdentity(v bridge.Identity) wire.BrowserIdentity {
	return wire.BrowserIdentity{
		ProfileId:      v.ProfileID,
		OwnerId:        v.OwnerID,
		SessionId:      v.SessionID,
		TaskId:         v.TaskID,
		TurnId:         v.TurnID,
		OperationId:    v.OperationID,
		TurnGeneration: strconv.FormatUint(v.TurnGeneration, 10),
	}
}

func fromIdentity(v wire.BrowserIdentity) bridge.Identity {
	return bridge.Identity{
		ProfileID:      v.ProfileId,
		OwnerID:        v.OwnerId,
		SessionID:      v.SessionId,
		TaskID:         v.TaskId,
		TurnID:         v.TurnId,
		OperationID:    v.OperationId,
		TurnGeneration: desktop.Uint(v.TurnGeneration),
	}
}

func toLease(v bridge.Lease) wire.BrowserLease {
	return wire.BrowserLease{
		Identity:          toIdentity(v.Identity),
		BackendGeneration: v.BackendGeneration,
		SlotOrdinal:       uint32(v.SlotOrdinal),
		SlotGeneration:    strconv.FormatUint(v.SlotGeneration, 10),
	}
}

func fromLease(v wire.BrowserLease) bridge.Lease {
	return bridge.Lease{
		Identity:          fromIdentity(v.Identity),
		BackendGeneration: v.BackendGeneration,
		SlotOrdinal:       uint8(v.SlotOrdinal),
		SlotGeneration:    desktop.Uint(v.SlotGeneration),
	}
}

func toBinding(v bridge.Binding) wire.BrowserBinding {
	return wire.BrowserBinding{
		ProviderState:      v.ProviderState,
		Lease:              toLease(v.Lease),
		ViewId:             v.ViewID,
		ViewGeneration:     strconv.FormatUint(v.ViewGeneration, 10),
		DocumentGeneration: strconv.FormatUint(v.DocumentGeneration, 10),
		ConversationId:     v.ConversationID,
	}
}

func fromBinding(v wire.BrowserBinding) bridge.Binding {
	return bridge.Binding{
		ProviderState:      v.ProviderState,
		Lease:              fromLease(v.Lease),
		ViewID:             v.ViewId,
		ViewGeneration:     desktop.Uint(v.ViewGeneration),
		DocumentGeneration: desktop.Uint(v.DocumentGeneration),
		ConversationID:     v.ConversationId,
	}
}
