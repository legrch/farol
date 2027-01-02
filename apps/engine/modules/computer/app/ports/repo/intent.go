package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// IntentGrants is the access Store as a read admission uses it.
type IntentGrants interface {
	ReadApprovalStatus(context.Context) (ApprovalStatus, error)
	AdmitParticipant(context.Context, AdmitParticipantParams) (*authority.Participant, error)
}
