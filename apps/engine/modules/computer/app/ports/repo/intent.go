package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// IntentStore is the access Store as a read admission uses it.
type IntentStore interface {
	Status(context.Context) (ApprovalStatus, error)
	Admit(context.Context, uint64, authority.Admission, authority.ParticipantAdmission) (*authority.Participant, error)
}
