package grant

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// View projects only the approval read under the Store gate. The Store
// admits the connector's already narrowed request against the owner's approval.
type View struct {
	store      repoport.Participants
	projection capabilityport.ApprovalProjection
}

var _ repoport.Participants = (*View)(nil)

type ViewDeps struct {
	Store      repoport.Participants
	Projection capabilityport.ApprovalProjection
}

func NewView(d ViewDeps) (*View, error) {
	if d.Store == nil || d.Projection == nil {
		return nil, unavailable()
	}
	return &View{
		store:      d.Store,
		projection: d.Projection,
	}, nil
}

func (v *View) project(a *authority.Approval) *authority.Approval {
	if a == nil {
		return nil
	}
	projected := v.projection.Project(a.Clone())
	if projected == nil {
		return nil
	}
	copy := projected.Clone()
	return &copy
}

func (v *View) WithOwnerApproval(ctx context.Context, inspect func(repoport.ApprovalStatus, *authority.Approval) error) error {
	if inspect == nil {
		return unavailable()
	}
	return v.store.WithOwnerApproval(ctx, func(status repoport.ApprovalStatus, a *authority.Approval) error {
		return inspect(status, v.project(a))
	})
}

func (v *View) WithSnapshot(ctx context.Context, params repoport.WithSnapshotParams) error {
	if params.Inspect == nil {
		return unavailable()
	}
	return v.store.WithSnapshot(ctx, repoport.WithSnapshotParams{
		ParticipantID: params.ParticipantID,
		Inspect: func(snapshot authority.Snapshot) error {
			snapshot.Approval = v.project(snapshot.Approval)
			if snapshot.Participant != nil {
				p := snapshot.Participant.Clone()
				snapshot.Participant = &p
			}
			return params.Inspect(snapshot)
		},
	})
}

func (v *View) ReadApprovalStatus(ctx context.Context) (repoport.ApprovalStatus, error) {
	return v.store.ReadApprovalStatus(ctx)
}

func (v *View) AdmitParticipant(ctx context.Context, params repoport.AdmitParticipantParams) (*authority.Participant, error) {
	return v.store.AdmitParticipant(ctx, params)
}

func (v *View) RevokeParticipant(ctx context.Context, id string) error {
	return v.store.RevokeParticipant(ctx, id)
}

func (v *View) WithdrawOriginalStopParticipant(ctx context.Context, params repoport.WithdrawOriginalStopParticipantParams) error {
	return v.store.WithdrawOriginalStopParticipant(ctx, params)
}
