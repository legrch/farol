package turn

import (
	"github.com/legrch/farol/apps/engine/kernel/domain/opaque"
)

// TurnBinding is captured by the Chat owner when it actually admits and binds a
// turn. TaskEpoch and ParticipantID belong to that admission, not provider/body
// generation, call ID, browser ordinal, provider status or a startup cache.
// This independent application value is not a Computer or wire DTO.
type TurnBinding struct {
	ProfileID         string
	BackendGeneration string
	OwnerID           string
	SessionID         string
	TaskID            string
	TaskEpoch         uint64
	ParticipantID     string
	TurnID            string
	OperationID       string
	TurnGeneration    uint64
}

// Identity is the logical turn of this admission.
func (b TurnBinding) Identity() Identity {
	return Identity{
		ProfileID:   b.ProfileID,
		OwnerID:     b.OwnerID,
		SessionID:   b.SessionID,
		TaskID:      b.TaskID,
		TurnID:      b.TurnID,
		OperationID: b.OperationID,
		Generation:  b.TurnGeneration,
	}
}

// Named reports that every identifier of the admission is well formed and its
// turn has a generation. It does not ask for the task epoch.
func (b TurnBinding) Named() bool {
	for _, value := range []string{b.ProfileID, b.BackendGeneration, b.OwnerID, b.SessionID, b.TaskID, b.ParticipantID, b.TurnID, b.OperationID} {
		if !opaque.Valid(value) {
			return false
		}
	}
	return b.TurnGeneration > 0
}

// Valid checks the complete admission used for account consent and delivery.
func (b TurnBinding) Valid() bool {
	return b.Named() && b.TaskEpoch > 0
}

type Binding struct {
	Reservation Reservation
	Document    Document
}
