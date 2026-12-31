package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// MemberStore is the access Store as the owner of the connector's participant
// uses it. Admit and RevokeParticipant write at one revision;
// WithdrawOriginalStopParticipant is bound to its original Stop.
type MemberStore interface {
	AccessRepository
	Status(context.Context) (ApprovalStatus, error)
	Admit(context.Context, uint64, authority.Admission, authority.ParticipantAdmission) (*authority.Participant, error)
	WithOwnerApproval(context.Context, func(ApprovalStatus, *authority.Approval) error) error
	RevokeParticipant(ctx context.Context, revision uint64, participantID string) error
	WithdrawOriginalStopParticipant(ctx context.Context, parentID, participantID string) error
}
