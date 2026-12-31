package turn

import (
	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
)

// Identity never contains a slot ordinal. Generation identifies the logical turn.
type Identity struct {
	ProfileID   string
	OwnerID     string
	SessionID   string
	TaskID      string
	TurnID      string
	OperationID string
	Generation  uint64
}

func (i Identity) sameTask(other Identity) bool {
	return i.OwnerID == other.OwnerID && i.SessionID == other.SessionID && i.TaskID == other.TaskID
}

func (i Identity) valid() bool {
	return opaque.Valid(i.ProfileID) && opaque.Valid(i.OwnerID) && opaque.Valid(i.SessionID) && opaque.Valid(i.TaskID) &&
		opaque.Valid(i.TurnID) && opaque.Valid(i.OperationID) && i.Generation > 0
}

// Reservation is a scheduler lease, not a durable task or native view identity.
type Reservation struct {
	Identity          Identity
	Ordinal           uint8
	Generation        uint64
	BackendGeneration string
}

// ProviderState says whether the surface is bound to a conversation of the provider.
type ProviderState string

const (
	ProviderHome  ProviderState = "home"
	ProviderBound ProviderState = "bound"
)

// Document names the exact Desktop-owned surface and navigation observation.
// ConversationID is a validated opaque provider handle, never a caller URL.
type Document struct {
	ProviderState      ProviderState
	ViewID             string
	ViewGeneration     uint64
	DocumentGeneration uint64
	ConversationID     string
}

// EffectiveProviderState preserves only legacy already-bound values. Home is never inferred.
func (d Document) EffectiveProviderState() ProviderState {
	if d.ProviderState == "" && opaque.Valid(d.ConversationID) {
		return ProviderBound
	}
	return d.ProviderState
}

func (d Document) valid() bool {
	if !opaque.Valid(d.ViewID) || d.ViewGeneration == 0 || d.DocumentGeneration == 0 {
		return false
	}
	switch d.EffectiveProviderState() {
	case ProviderHome:
		return d.ConversationID == ""
	case ProviderBound:
		return opaque.Valid(d.ConversationID)
	}
	return false
}
