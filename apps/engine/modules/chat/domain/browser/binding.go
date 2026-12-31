// Package browser holds Chat's own values of one browser binding: its identity,
// the observation page and the Send witness, with the rules that judge them.
// They are not independently authored Desktop wire schemas.
package browser

import "github.com/legrch/farol/apps/engine/modules/chat/domain/turn"

// RequestIdentity is explicitly mapped from the turn's identity by LeaseOf.
// No alias to a transport DTO, UI type or domain entity is used.
type RequestIdentity struct {
	ProfileID      string
	OwnerID        string
	SessionID      string
	TaskID         string
	TurnID         string
	OperationID    string
	TurnGeneration uint64
}

type Lease struct {
	Identity          RequestIdentity
	BackendGeneration string
	SlotOrdinal       uint8
	SlotGeneration    uint64
}

type ProviderState string

const (
	ProviderHome  ProviderState = "home"
	ProviderBound ProviderState = "bound"
)

type Binding struct {
	ProviderState      ProviderState
	Lease              Lease
	ViewID             string
	ViewGeneration     uint64
	DocumentGeneration uint64
	ConversationID     string
}

// LeaseOf is the browser's lease of one scheduler reservation.
func LeaseOf(r turn.Reservation) Lease {
	i := r.Identity
	return Lease{Identity: RequestIdentity{ProfileID: i.ProfileID, OwnerID: i.OwnerID, SessionID: i.SessionID, TaskID: i.TaskID, TurnID: i.TurnID, OperationID: i.OperationID, TurnGeneration: i.Generation}, BackendGeneration: r.BackendGeneration, SlotOrdinal: r.Ordinal, SlotGeneration: r.Generation}
}

// BindingOf is the browser's binding of one bound turn.
func BindingOf(b turn.Binding) Binding {
	d := b.Document
	return Binding{ProviderState: ProviderState(d.ProviderState), Lease: LeaseOf(b.Reservation), ViewID: d.ViewID, ViewGeneration: d.ViewGeneration, DocumentGeneration: d.DocumentGeneration, ConversationID: d.ConversationID}
}
