package connector

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connectorsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/execution"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
)

// Verification consumes the workspace's published contract. Preserve its
// classified read refusal instead of turning that independent DTO into a lost
// owner result. An incomplete one-shot proof stays unknown and cannot replay.
func verificationOutcome(value any, err error) (*envelope.Outcome, error) {
	var workspace *workspacect.Failure
	if errors.As(err, &workspace) {
		return &envelope.Outcome{Status: "refused", Code: workspace.Code}, nil
	}
	var policy *authority.Failure
	if errors.As(err, &policy) && policy.Code == "COMPUTER_CONNECTOR_VERIFICATION_UNCONFIRMED" {
		return &envelope.Outcome{Status: "unknown", Code: policy.Code}, nil
	}
	return envelope.Result(value, err)
}

// stateToWire is a disclosed state as the desktop's wire spells it.
func stateToWire(s domain.VerificationState) *wire.ComputerConnectorVerificationState {
	return &wire.ComputerConnectorVerificationState{Binding: BindingToWire(s.Binding), CheckId: s.CheckID, ReceiptSha256: s.ReceiptSHA256,
		Receipt: pointer(s.Receipt, func(r domain.VerificationReceipt) wire.ComputerConnectorVerificationReceipt {
			return wire.ComputerConnectorVerificationReceipt{Binding: BindingToWire(r.Binding), Execution: ExecutionToWire(r.Execution),
				ChallengeSha256: r.ChallengeSHA256, WorkspaceId: r.WorkspaceID, CallIdSha256: r.CallIDSHA256, EntryCount: r.EntryCount, Truncated: r.Truncated}
		}),
		CatalogueReceipt: pointer(s.CatalogueReceipt, func(r domain.CatalogueReceipt) wire.ComputerConnectorCatalogueVerificationReceipt {
			return wire.ComputerConnectorCatalogueVerificationReceipt{Binding: BindingToWire(r.Binding), Execution: ExecutionToWire(r.Execution),
				ChallengeSha256: r.ChallengeSHA256, CallIdSha256: r.CallIDSHA256, WorkspaceCount: r.WorkspaceCount}
		})}
}

// The request is validated before the session's admission; the session owns
// the verification sequence.
func (a Session) verificationMethodFor(slot session.SlotHandle, catalogue bool) envelope.Method {
	return envelope.Method{Handle: func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
		inputType := "ComputerConnectorVerify"
		if catalogue {
			inputType = "ComputerConnectorCatalogueVerify"
		}
		if request.OperationID != "" || ipc.ValidateJSON(request.Body) != nil || wire.Validate(inputType, request.Body) != nil {
			return envelope.InvalidRequest()
		}
		var in wire.ComputerConnectorVerify
		if json.Unmarshal(request.Body, &in) != nil {
			return envelope.InvalidRequest()
		}
		out, err := a.Verify(ctx, session.VerifyCommand{Slot: slot, Catalogue: catalogue, Challenge: in.Challenge, WorkspaceID: in.WorkspaceId, CallID: in.CallId})
		if err != nil {
			return verificationOutcome(nil, err)
		}
		return verificationOutcome(stateToWire(out.State), nil)
	}}
}

// The trusted desktop host observes its current slot. A connector socket must
// remain bound to the exact retained slot that originally published that socket.
// The request is validated before the session's admission.
func (a Session) verificationObservationMethod(expected session.SlotHandle) envelope.Method {
	return envelope.Method{Handle: func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
		if request.OperationID != "" || ipc.ValidateJSON(request.Body) != nil || wire.Validate("ComputerConnectorVerificationQuery", request.Body) != nil {
			return envelope.InvalidRequest()
		}
		var in wire.ComputerConnectorVerificationQuery
		if json.Unmarshal(request.Body, &in) != nil {
			return envelope.InvalidRequest()
		}
		out, err := a.ObserveVerification(ctx, session.ObserveVerificationQuery{Slot: expected, Binding: BindingFromWire(in.Binding), CheckID: in.CheckId})
		if err != nil {
			return verificationOutcome(nil, err)
		}
		return verificationOutcome(stateToWire(out.State), nil)
	}}
}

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
