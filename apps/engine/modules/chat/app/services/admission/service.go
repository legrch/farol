// Package admission projects the existing ordinary Chat owner for Computer.
// It creates no admission, task lifecycle, grant, journal or browser operation.
package admission

import (
	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

type Code string

func (c Code) Error() string { return string(c) }

const (
	Invalid     Code = "CHAT_ADMISSION_INVALID"
	Unavailable Code = "CHAT_ADMISSION_UNAVAILABLE"
	Mismatch    Code = "CHAT_ADMISSION_MISMATCH"
	Unsettled   Code = "CHAT_ADMISSION_UNSETTLED"
	Cancelled   Code = "CHAT_ADMISSION_CANCELLED"
)

// TaskBinding is membership/correlation, not a Computer grant or execution lease.
// Its values come only from the live owning admission under the callback gate.
type TaskBinding struct {
	OwnerID, SessionID, TaskID string
	TaskEpoch                  uint64
	ParticipantID, TurnID      string
}

// Guard pins the original owner for each synchronous inspection.
type Guard struct {
	owner capability.BoundTurn
	fixed turn.TurnBinding
}

// New captures the owner handle and its immutable route correlation. Neither
// construction nor Binding alone grants current admission; every phase calls
// WithCurrent again. Trusted composition supplies the actual owning handle.
func New(owner capability.BoundTurn) (*Guard, error) {
	if owner == nil {
		return nil, Unavailable
	}
	fixed := owner.Binding()
	if !validBinding(fixed) {
		return nil, Invalid
	}
	return &Guard{owner: owner, fixed: fixed}, nil
}

func identity(binding turn.TurnBinding) turn.Identity {
	return turn.Identity{ProfileID: binding.ProfileID, OwnerID: binding.OwnerID,
		SessionID: binding.SessionID, TaskID: binding.TaskID, TurnID: binding.TurnID,
		OperationID: binding.OperationID, Generation: binding.TurnGeneration}
}

func validBinding(binding turn.TurnBinding) bool {
	for _, value := range []string{binding.ProfileID, binding.BackendGeneration,
		binding.OwnerID, binding.SessionID, binding.TaskID, binding.ParticipantID,
		binding.TurnID, binding.OperationID} {
		if !opaque.Valid(value) {
			return false
		}
	}
	return binding.TurnGeneration > 0
}
