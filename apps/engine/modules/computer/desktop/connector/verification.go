package connector

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connectorsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/execution"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// InspectVerification builds the workspace service over the verification's
// lease and the slot's route; its refusals cross as the contract's do.
func (c *Connector) InspectVerification(ctx context.Context, parts *Parts, lease capability.VerificationLease, in capability.VerificationInspection) (*capability.VerificationInspected, error) {
	service, err := workspacesvc.NewForExecution(lease, parts.Route.Workspace, parts.Route.Clock)
	if err != nil {
		return nil, err
	}
	out, err := service.Verify(ctx, workspacesvc.VerifyQuery{VerificationInspection: in})
	if err != nil {
		return nil, workspacect.Refusal(err)
	}
	return &out.VerificationInspected, nil
}

// AdmitVerification admits the one lease of a verification on the slot's route.
func (c *Connector) AdmitVerification(ctx context.Context, parts *Parts, catalogue bool) (capability.VerificationLease, error) {
	admit := func(ctx context.Context) (*execution.Lease, error) { return parts.Route.Admit(ctx, authority.List) }
	if catalogue {
		admit = parts.Route.AdmitCatalogue
	}
	lease, err := admit(ctx)
	if err != nil {
		return nil, err
	}
	return lease, nil
}

// VerificationOwner is the slot's owner as the verification uses it, nil
// without one.
func (c *Connector) VerificationOwner(parts *Parts) capability.VerificationOwner {
	if parts == nil || parts.Owner == nil {
		return nil
	}
	return connectorsvc.Borrow(parts.Owner)
}
