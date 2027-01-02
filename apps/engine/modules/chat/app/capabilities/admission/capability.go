// Package admission projects the existing ordinary Chat owner for Computer.
// It creates no admission, task lifecycle, grant, journal or browser operation.
package admission

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

type Code string

func (c Code) Error() string {
	return string(c)
}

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
	OwnerID       string
	SessionID     string
	TaskID        string
	TaskEpoch     uint64
	ParticipantID string
	TurnID        string
}

// Capability pins the original owner for each synchronous inspection.
type Capability struct {
	owner capabilityport.BoundTurn
	fixed turn.TurnBinding
}

// New captures the owner handle and its immutable route correlation. Neither
// construction nor Binding alone grants current admission; every phase calls
// WithCurrent again. Trusted composition supplies the actual owning handle.
func New(owner capabilityport.BoundTurn) (*Capability, error) {
	if owner == nil {
		return nil, Unavailable
	}
	fixed := owner.Binding()
	if !fixed.Named() {
		return nil, Invalid
	}
	return &Capability{
		owner: owner,
		fixed: fixed,
	}, nil
}
