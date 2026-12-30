package turn

import "github.com/legrch/farol/apps/engine/kernel/domain/id"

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

// Valid checks the complete admission used for account consent and delivery.
func (b TurnBinding) Valid() bool {
	for _, value := range []string{b.ProfileID, b.BackendGeneration, b.OwnerID, b.SessionID, b.TaskID, b.ParticipantID, b.TurnID, b.OperationID} {
		if !id.Valid(value) {
			return false
		}
	}
	return b.TaskEpoch > 0 && b.TurnGeneration > 0
}
