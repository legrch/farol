package boot

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/app/services/execution"
	workspacesvc "github.com/legrch/farol/modules/computer/app/services/workspace"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	"github.com/legrch/farol/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/modules/computer/domain/connector"
)

// Verification ports the session service calls.
func (s *computerConnector) RefreshSlotApproval(ctx context.Context, parts *connectorParts) error {
	return s.root.refreshApproval(ctx, parts.renewal)
}

// InspectVerification builds the workspace service over the verification's
// lease and the slot's route; its refusals cross as the contract's do.
func (s *computerConnector) InspectVerification(ctx context.Context, parts *connectorParts, lease port.VerificationLease, in port.VerificationInspection) (*port.VerificationInspected, error) {
	service, err := workspacesvc.NewForExecution(lease, parts.route.workspace, parts.route.clock)
	if err != nil {
		return nil, err
	}
	out, err := service.Verify(ctx, workspacesvc.VerifyQuery{VerificationInspection: in})
	if err != nil {
		return nil, workspacect.Refusal(err)
	}
	return &out.VerificationInspected, nil
}

func (s *computerConnector) AdmitVerification(ctx context.Context, parts *connectorParts, catalogue bool) (port.VerificationLease, error) {
	admit := func(ctx context.Context) (*execution.Lease, error) { return parts.route.admit(ctx, authority.List) }
	if catalogue {
		admit = parts.route.admitCatalogue
	}
	lease, err := admit(ctx)
	if err != nil {
		return nil, err
	}
	return lease, nil
}
func (s *computerConnector) Disclose(ctx context.Context, parts *connectorParts, lease port.VerificationLease, binding connectordomain.Binding, e connectordomain.Execution) (port.VerificationDisclosure, error) {
	state, err := connectordesktop.VerificationState(ctx, parts.owner, binding, e, lease)
	if err != nil {
		return nil, err
	}
	return state, nil
}
func (s *computerConnector) VerificationOwner(parts *connectorParts) port.VerificationOwner {
	if parts == nil || parts.owner == nil {
		return nil
	}
	return parts.owner
}
