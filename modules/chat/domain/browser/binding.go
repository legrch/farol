// Package browser holds Chat's own values of one browser binding: its identity,
// the observation page and the Send witness, with the rules that judge them.
// They are not independently authored Desktop wire schemas.
package browser

// RequestIdentity is explicitly mapped to domain identity by the Chat service.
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
