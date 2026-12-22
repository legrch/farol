package bridge

type Identity struct {
	ProfileID, OwnerID, SessionID, TaskID, TurnID, OperationID string
	TurnGeneration                                             uint64
}

type Lease struct {
	Identity          Identity
	BackendGeneration string
	SlotOrdinal       uint8
	SlotGeneration    uint64
}

type Binding struct {
	ProviderState                      string
	Lease                              Lease
	ViewID                             string
	ViewGeneration, DocumentGeneration uint64
	ConversationID                     string
}
