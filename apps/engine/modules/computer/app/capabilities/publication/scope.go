package publication

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// scopedLease narrows the owner's approval only while the receipt is current.
type scopedLease struct {
	owner      capabilityport.CurrentOwnerApproval
	projection capabilityport.ApprovalProjection
	root       *Capability
}

func (l scopedLease) WithCurrent(ctx context.Context, inspect func(*authority.Approval) error) error {
	if inspect == nil {
		return workspace.Unavailable()
	}
	return l.owner.WithCurrent(ctx, func(raw *authority.Approval) error {
		current := project(l.projection, raw)
		if current == nil {
			return workspace.Unavailable()
		}
		copy := current.Clone()
		return inspect(&copy)
	})
}

func project(projection capabilityport.ApprovalProjection, raw *authority.Approval) *authority.Approval {
	if raw == nil || projection == nil {
		return raw
	}
	return projection.Project(raw.Clone())
}
