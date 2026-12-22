package turn

// TurnBinding is captured by the Chat owner when it actually admits and binds a
// turn. TaskEpoch and ParticipantID belong to that admission, not provider/body
// generation, call ID, browser ordinal, provider status or a startup cache.
// This independent application value is not a Computer or wire DTO.
type TurnBinding struct {
	ProfileID, BackendGeneration       string
	OwnerID, SessionID, TaskID         string
	TaskEpoch                          uint64
	ParticipantID, TurnID, OperationID string
	TurnGeneration                     uint64
}
