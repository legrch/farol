package grant

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// View projects only the approval read under the Store gate. The Store
// admits the connector's already narrowed request against the owner's approval.
type View struct {
	store      repo.MemberStore
	projection capability.ApprovalProjection
}

var _ repo.MemberStore = (*View)(nil)

type ViewDeps struct {
	Store      repo.MemberStore
	Projection capability.ApprovalProjection
}

func NewView(d ViewDeps) (*View, error) {
	if d.Store == nil || d.Projection == nil {
		return nil, unavailable()
	}
	return &View{store: d.Store, projection: d.Projection}, nil
}

func (v *View) project(a *authority.Approval) *authority.Approval {
	if a == nil {
		return nil
	}
	projected, ok := v.projection.Project(a.Clone())
	if !ok || projected == nil {
		return nil
	}
	copy := projected.Clone()
	return &copy
}

func (v *View) WithOwnerApproval(ctx context.Context, inspect func(repo.ApprovalStatus, *authority.Approval) error) error {
	if inspect == nil {
		return unavailable()
	}
	return v.store.WithOwnerApproval(ctx, func(status repo.ApprovalStatus, a *authority.Approval) error {
		return inspect(status, v.project(a))
	})
}

func (v *View) WithSnapshot(ctx context.Context, id string, inspect func(authority.Snapshot) error) error {
	if inspect == nil {
		return unavailable()
	}
	return v.store.WithSnapshot(ctx, id, func(snapshot authority.Snapshot) error {
		snapshot.Approval = v.project(snapshot.Approval)
		if snapshot.Participant != nil {
			p := snapshot.Participant.Clone()
			snapshot.Participant = &p
		}
		return inspect(snapshot)
	})
}

func (v *View) Status(ctx context.Context) (repo.ApprovalStatus, error) {
	return v.store.Status(ctx)
}

func (v *View) Admit(ctx context.Context, params repo.ParticipantParams) (*authority.Participant, error) {
	return v.store.Admit(ctx, params)
}

func (v *View) RevokeParticipant(ctx context.Context, id string) error {
	return v.store.RevokeParticipant(ctx, id)
}

func (v *View) WithdrawOriginalStopParticipant(ctx context.Context, params repo.WithdrawOriginalStopParticipantParams) error {
	return v.store.WithdrawOriginalStopParticipant(ctx, params)
}
