package exchange

import (
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// Explicit consumer-owned value mapping. Private Chat structs never become wire
// definitions and no arbitrary method, URL, script or JSON invocation is accepted.
func toIdentity(v browser.RequestIdentity) wire.BrowserIdentity {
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

func fromIdentity(v wire.BrowserIdentity) browser.RequestIdentity {
	return browser.RequestIdentity{
		ProfileID:      v.ProfileId,
		OwnerID:        v.OwnerId,
		SessionID:      v.SessionId,
		TaskID:         v.TaskId,
		TurnID:         v.TurnId,
		OperationID:    v.OperationId,
		TurnGeneration: number(v.TurnGeneration),
	}
}

func toLease(v browser.Lease) wire.BrowserLease {
	return wire.BrowserLease{
		Identity:          toIdentity(v.Identity),
		BackendGeneration: v.BackendGeneration,
		SlotOrdinal:       uint32(v.SlotOrdinal),
		SlotGeneration:    strconv.FormatUint(v.SlotGeneration, 10),
	}
}

func fromLease(v wire.BrowserLease) browser.Lease {
	return browser.Lease{
		Identity:          fromIdentity(v.Identity),
		BackendGeneration: v.BackendGeneration,
		SlotOrdinal:       uint8(v.SlotOrdinal),
		SlotGeneration:    number(v.SlotGeneration),
	}
}

func toBinding(v browser.Binding) wire.BrowserBinding {
	return wire.BrowserBinding{
		ProviderState:      string(v.ProviderState),
		Lease:              toLease(v.Lease),
		ViewId:             v.ViewID,
		ViewGeneration:     strconv.FormatUint(v.ViewGeneration, 10),
		DocumentGeneration: strconv.FormatUint(v.DocumentGeneration, 10),
		ConversationId:     v.ConversationID,
	}
}

func fromBinding(v wire.BrowserBinding) browser.Binding {
	return browser.Binding{
		ProviderState:      browser.ProviderState(v.ProviderState),
		Lease:              fromLease(v.Lease),
		ViewID:             v.ViewId,
		ViewGeneration:     number(v.ViewGeneration),
		DocumentGeneration: number(v.DocumentGeneration),
		ConversationID:     v.ConversationId,
	}
}

// number reads a decimal the wire schema already validated: validate first.
func number(value string) uint64 {
	parsed, _ := strconv.ParseUint(value, 10, 64)
	return parsed
}
