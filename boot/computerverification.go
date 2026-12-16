package boot

import (
	"context"
	"strconv"

	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/app/services/execution"
	workspacesvc "github.com/legrch/farol/modules/computer/app/services/workspace"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	"github.com/legrch/farol/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/modules/computer/domain/connector"
)

func (s *computerConnector) RefreshSlotApproval(ctx context.Context, parts *connectorParts) error {
	return s.root.refreshApproval(ctx, parts.renewal)
}

// InspectVerification runs the one workspace inspection, or the explicitly
// empty catalogue, of a verification under its lease and checks that the
// contract answered exactly this request.
func (s *computerConnector) InspectVerification(ctx context.Context, parts *connectorParts, lease port.VerificationLease, in port.VerificationInspection) (*port.VerificationInspected, error) {
	service, err := workspacesvc.NewForExecution(lease, parts.route.workspace, parts.route.clock)
	if err != nil {
		return nil, err
	}
	e := in.Execution
	epoch, _ := strconv.ParseUint(e.TaskEpoch, 10, 64)
	generation, _ := strconv.ParseUint(e.Generation, 10, 64)
	if in.Catalogue {
		input := workspacect.CatalogueRequest{OwnerID: e.OwnerID, SessionID: e.SessionID, TaskID: e.TaskID, TaskEpoch: epoch,
			ParticipantID: e.ParticipantID, TurnID: e.TurnID, Generation: generation, CallID: in.CallID}
		out, err := workspacect.New(service).Catalogue(ctx, input)
		if err != nil {
			return nil, err
		}
		if out == nil || out.OwnerID != input.OwnerID || out.SessionID != input.SessionID || out.TaskID != input.TaskID || out.TaskEpoch != input.TaskEpoch ||
			out.ParticipantID != input.ParticipantID || out.TurnID != input.TurnID || out.Generation != input.Generation || out.CallID != input.CallID || out.Workspaces == nil || len(out.Workspaces) != 0 {
			return nil, workspacect.StoreUnavailable()
		}
		return &port.VerificationInspected{CallID: out.CallID}, nil
	}
	input := workspacect.ContextRequest{OwnerID: e.OwnerID, SessionID: e.SessionID, TaskID: e.TaskID, TaskEpoch: epoch,
		ParticipantID: e.ParticipantID, TurnID: e.TurnID, Generation: generation, CallID: in.CallID, WorkspaceID: in.WorkspaceID, RelativePath: "."}
	out, err := workspacect.New(service).Inspect(ctx, input)
	if err != nil {
		return nil, err
	}
	if out == nil || out.OwnerID != input.OwnerID || out.SessionID != input.SessionID || out.TaskID != input.TaskID || out.TaskEpoch != input.TaskEpoch ||
		out.ParticipantID != input.ParticipantID || out.TurnID != input.TurnID || out.Generation != input.Generation || out.CallID != input.CallID ||
		out.WorkspaceID != input.WorkspaceID || out.RelativePath != "." || out.Scope != "subtree" {
		return nil, workspacect.StoreUnavailable()
	}
	return &port.VerificationInspected{WorkspaceID: out.WorkspaceID, CallID: out.CallID}, nil
}

// Verification ports the session service calls.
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
