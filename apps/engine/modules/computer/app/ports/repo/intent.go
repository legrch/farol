package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// IntentGrants is the access Store as a read admission uses it.
type IntentGrants interface {
	Status(context.Context) (ApprovalStatus, error)
	Admit(context.Context, ParticipantParams) (*authority.Participant, error)
}
