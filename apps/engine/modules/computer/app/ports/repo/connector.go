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
	Admit(context.Context, ParticipantParams) (*authority.Participant, error)
	WithOwnerApproval(context.Context, func(ApprovalStatus, *authority.Approval) error) error
	RevokeParticipant(context.Context, RevokeParticipantParams) error
	WithdrawOriginalStopParticipant(context.Context, WithdrawOriginalStopParticipantParams) error
}

type ParticipantParams struct {
	Revision    uint64
	Admission   authority.Admission
	Participant authority.ParticipantAdmission
}

type RevokeParticipantParams struct {
	Revision      uint64
	ParticipantID string
}

type WithdrawOriginalStopParticipantParams struct {
	ParentID      string
	ParticipantID string
}
