package access

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/fault"
)

// Held is the access Store a root holds. WithOwnerApproval is its protected read
// of the owner approval and UpdateApprovalWithPublication its renewal
// publication.
type Held interface {
	repoport.AccessRepository
	Status(context.Context) (Status, error)
	UpdateApproval(context.Context, repoport.ApprovalParams) error
	Admit(context.Context, repoport.AdmitParticipantParams) (*authority.Participant, error)
	RevokeParticipant(context.Context, string) error
	WithdrawOriginalStopParticipant(context.Context, repoport.WithdrawOriginalStopParticipantParams) error
	WithOwnerApproval(context.Context, func(Status, *authority.Approval) error) error
	UpdateApprovalWithPublication(context.Context, repoport.UpdateApprovalWithPublicationParams) error
}

var (
	_ Held                  = (*Repo)(nil)
	_ repoport.Publications = Publication{}
	_ repoport.IntentGrants = Publication{}
	_ repoport.Participants = Publication{}
)

// Publication is the held access Store as the publication service and the owner
// of the connector's participant use it.
// Each call asks held, so it follows the Store the composition holds now.
type Publication struct {
	held func() Held
}

// NewPublication adapts the Store held returns.
func NewPublication(held func() Held) Publication {
	return Publication{held: held}
}

func approvalStatus(status Status) repoport.ApprovalStatus {
	return repoport.ApprovalStatus{
		Revision:        status.Revision,
		Generation:      status.Generation,
		ApprovalPresent: status.ApprovalPresent,
	}
}

// WithSnapshot reads one participant's access snapshot.
func (p Publication) WithSnapshot(ctx context.Context, params repoport.WithSnapshotParams) error {
	return p.held().WithSnapshot(ctx, params)
}

// AdmitParticipant records one participant admission at revision.
func (p Publication) AdmitParticipant(ctx context.Context, params repoport.AdmitParticipantParams) (*authority.Participant, error) {
	return p.held().Admit(ctx, params)
}

// RevokeParticipant revokes and confirms one participant.
func (p Publication) RevokeParticipant(ctx context.Context, id string) error {
	return p.held().RevokeParticipant(ctx, id)
}

// WithdrawOriginalStopParticipant withdraws the participant of one original Stop.
func (p Publication) WithdrawOriginalStopParticipant(ctx context.Context, params repoport.WithdrawOriginalStopParticipantParams) error {
	return p.held().WithdrawOriginalStopParticipant(ctx, params)
}

// ReadApprovalStatus is the protected approval state.
func (p Publication) ReadApprovalStatus(ctx context.Context) (repoport.ApprovalStatus, error) {
	status, err := p.held().Status(ctx)
	return approvalStatus(status), err
}

// UpdateApproval publishes an approval at revision.
func (p Publication) UpdateApproval(ctx context.Context, params repoport.ApprovalParams) error {
	return p.held().UpdateApproval(ctx, params)
}

// WithOwnerApproval inspects the owner approval under the Store gate.
func (p Publication) WithOwnerApproval(ctx context.Context, inspect func(repoport.ApprovalStatus, *authority.Approval) error) error {
	return p.held().WithOwnerApproval(ctx, func(status Status, a *authority.Approval) error { return inspect(approvalStatus(status), a) })
}

// UpdateApprovalWithPublication publishes a renewal, running publish under the
// Store gate.
func (p Publication) UpdateApprovalWithPublication(ctx context.Context, input repoport.UpdateApprovalWithPublicationParams) error {
	params := input.Approval
	publish := input.Publish

	return p.held().UpdateApprovalWithPublication(ctx, repoport.UpdateApprovalWithPublicationParams{
		Approval: params,
		Publish:  publish,
	})
}

// OutcomeUnknown reports a Store error whose effect may have happened.
func (p Publication) OutcomeUnknown(err error) bool {
	return fault.OutcomeUnknown(err)
}
