package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Participants is the access Store as the owner of the connector's participant
// uses it. RevokeParticipant commits and confirms under one Store lock;
// WithdrawOriginalStopParticipant is bound to its original Stop.
type Participants interface {
	AccessRepository
	ReadApprovalStatus(context.Context) (ApprovalStatus, error)
	AdmitParticipant(context.Context, AdmitParticipantParams) (*authority.Participant, error)
	WithOwnerApproval(context.Context, func(ApprovalStatus, *authority.Approval) error) error
	RevokeParticipant(context.Context, string) error
	WithdrawOriginalStopParticipant(context.Context, WithdrawOriginalStopParticipantParams) error
}

type AdmitParticipantParams struct {
	Revision    uint64
	Admission   authority.Admission
	Participant authority.ParticipantAdmission
}

type WithdrawOriginalStopParticipantParams struct {
	ParentID      string
	ParticipantID string
}
