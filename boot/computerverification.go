package boot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/app/services/execution"
	"github.com/legrch/farol/modules/computer/app/services/session"
	workspacesvc "github.com/legrch/farol/modules/computer/app/services/workspace"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	"github.com/legrch/farol/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

// Verification consumes the workspace's published contract. Preserve its
// classified read refusal instead of turning that independent DTO into a lost
// owner result. An incomplete one-shot proof stays unknown and cannot replay.
func connectorVerificationOutcome(value any, err error) (*desktop.Outcome, error) {
	var workspace *workspacect.Failure
	if errors.As(err, &workspace) {
		return &desktop.Outcome{Status: "refused", Code: workspace.Code}, nil
	}
	var policy *authority.Failure
	if errors.As(err, &policy) && policy.Code == "COMPUTER_CONNECTOR_VERIFICATION_UNCONFIRMED" {
		return &desktop.Outcome{Status: "unknown", Code: policy.Code}, nil
	}
	return desktop.Result(value, err)
}

func connectorVerificationState(ctx context.Context, owner port.VerificationOwner, binding connectordomain.Binding, e connectordomain.Execution, lease *execution.Lease) (*wire.ComputerConnectorVerificationState, error) {
	proof, err := owner.CurrentVerification(ctx)
	if err != nil {
		return nil, err
	}
	state := &wire.ComputerConnectorVerificationState{Binding: connectordesktop.BindingToWire(binding)}
	// Historical host/socket status IDs are not exposed by default. Only an
	// exact matching query for an ARMED current attempt may carry an ACK.
	if proof != nil {
		call := sha256.Sum256([]byte(proof.CallID))
		var receiptValue any
		receipt := &wire.ComputerConnectorVerificationReceipt{Binding: state.Binding, Execution: connectordesktop.ExecutionToWire(e),
			ChallengeSha256: hex.EncodeToString(proof.ChallengeDigest[:]), WorkspaceId: proof.WorkspaceID,
			CallIdSha256: hex.EncodeToString(call[:]), EntryCount: proof.EntryCount, Truncated: proof.Truncated}
		state.Receipt, receiptValue = receipt, receipt
		receiptType := "ComputerConnectorVerificationReceipt"
		if proof.Catalogue {
			if proof.WorkspaceID != "" || proof.EntryCount != 0 || proof.Truncated {
				return nil, workspacect.StoreUnavailable()
			}
			state.Receipt = nil
			state.CatalogueReceipt = &wire.ComputerConnectorCatalogueVerificationReceipt{Binding: state.Binding, Execution: connectordesktop.ExecutionToWire(e),
				ChallengeSha256: hex.EncodeToString(proof.ChallengeDigest[:]), CallIdSha256: hex.EncodeToString(call[:]), WorkspaceCount: 0}
			receiptValue, receiptType = state.CatalogueReceipt, "ComputerConnectorCatalogueVerificationReceipt"
		}
		data, encodeErr := json.Marshal(receiptValue)
		if encodeErr != nil || wire.Validate(receiptType, data) != nil {
			return nil, workspacect.StoreUnavailable()
		}
		digest := sha256.Sum256(data)
		value := hex.EncodeToString(digest[:])
		state.ReceiptSha256 = &value
	}
	// One operation lease encloses final disclosure after the owner observation.
	// Do not reenter the connector owner from this snapshot callback.
	if err = lease.WithSnapshot(ctx, e.ParticipantID, func(port.AccessSnapshot) error {
		data, e := json.Marshal(state)
		if e != nil || wire.Validate("ComputerConnectorVerificationState", data) != nil {
			return workspacect.StoreUnavailable()
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return state, nil
}

func (s *computerConnector) verificationMethod(slot *connectorSlot) desktop.Method {
	return s.verificationMethodFor(slot, false)
}

func (s *computerConnector) catalogueVerificationMethod(slot *connectorSlot) desktop.Method {
	return s.verificationMethodFor(slot, true)
}

func (s *computerConnector) verificationMethodFor(slot *connectorSlot, catalogue bool) desktop.Method {
	return desktop.Method{Handle: func(ctx context.Context, request desktop.Request) (*desktop.Outcome, error) {
		inputType := "ComputerConnectorVerify"
		if catalogue {
			inputType = "ComputerConnectorCatalogueVerify"
		}
		if request.OperationID != "" || ipc.ValidateJSON(request.Body) != nil || wire.Validate(inputType, request.Body) != nil {
			return desktop.InvalidRequest()
		}
		var in wire.ComputerConnectorVerify
		if json.Unmarshal(request.Body, &in) != nil {
			return desktop.InvalidRequest()
		}
		scope, err := s.enter(ctx)
		if err != nil {
			return connectorVerificationOutcome(nil, err)
		}
		defer scope.Leave()
		if scope.Current() != slot || slot.Closing() || slot.StartupUncertain() {
			return connectorVerificationOutcome(nil, workspacect.StoreUnavailable())
		}
		digest := sha256.Sum256([]byte(in.Challenge))
		renewal := slot.Attachment().renewal
		if err := s.root.refreshApproval(ctx, renewal); err != nil {
			return connectorVerificationOutcome(nil, err)
		}
		owner := slot.Attachment().owner
		if err := owner.CheckVerificationChallenge(ctx, digest); err != nil {
			return connectorVerificationOutcome(nil, err)
		}
		previous, err := owner.CurrentVerification(ctx)
		if err != nil {
			return connectorVerificationOutcome(nil, err)
		}
		if previous == nil {
			var err error
			if catalogue {
				err = owner.BeginCatalogueVerification(ctx, digest, in.CallId)
			} else {
				err = owner.BeginVerification(ctx, digest, in.WorkspaceId, in.CallId)
			}
			if err != nil {
				return connectorVerificationOutcome(nil, err)
			}
		}
		var lease *execution.Lease
		if catalogue {
			lease, err = slot.Attachment().route.admitCatalogue(ctx)
		} else {
			lease, err = slot.Attachment().route.admit(ctx, authority.List)
		}
		if err != nil {
			return connectorVerificationOutcome(nil, err)
		}
		if previous != nil {
			if previous.Catalogue != catalogue || previous.WorkspaceID != in.WorkspaceId || previous.ChallengeDigest != digest {
				return connectorVerificationOutcome(nil, workspacect.StoreUnavailable())
			}
			state, err := connectorVerificationState(ctx, owner, slot.Binding(), slot.Execution(), lease)
			return connectorVerificationOutcome(state, err)
		}
		service, err := workspacesvc.NewForExecution(lease, slot.Attachment().route.workspace, slot.Attachment().route.clock)
		if err != nil {
			return connectorVerificationOutcome(nil, err)
		}
		e := slot.Execution()
		epoch, _ := strconv.ParseUint(e.TaskEpoch, 10, 64)
		generation, _ := strconv.ParseUint(e.Generation, 10, 64)
		if catalogue {
			input := workspacect.CatalogueRequest{OwnerID: e.OwnerID, SessionID: e.SessionID, TaskID: e.TaskID, TaskEpoch: epoch,
				ParticipantID: e.ParticipantID, TurnID: e.TurnID, Generation: generation, CallID: in.CallId}
			out, err := workspacect.New(service).Catalogue(ctx, input)
			if err != nil {
				return connectorVerificationOutcome(nil, err)
			}
			if out == nil || out.OwnerID != input.OwnerID || out.SessionID != input.SessionID || out.TaskID != input.TaskID || out.TaskEpoch != input.TaskEpoch ||
				out.ParticipantID != input.ParticipantID || out.TurnID != input.TurnID || out.Generation != input.Generation || out.CallID != input.CallID || out.Workspaces == nil || len(out.Workspaces) != 0 {
				return connectorVerificationOutcome(nil, workspacect.StoreUnavailable())
			}
			observed := port.ConnectorVerification{Host: slot.Host(), Binding: lease.Binding(), ChallengeDigest: digest, CallID: out.CallID, Catalogue: true}
			if err := owner.RecordVerification(ctx, digest, observed); err != nil {
				return connectorVerificationOutcome(nil, err)
			}
			state, err := connectorVerificationState(ctx, owner, slot.Binding(), slot.Execution(), lease)
			return connectorVerificationOutcome(state, err)
		}
		input := workspacect.ContextRequest{OwnerID: e.OwnerID, SessionID: e.SessionID, TaskID: e.TaskID, TaskEpoch: epoch,
			ParticipantID: e.ParticipantID, TurnID: e.TurnID, Generation: generation, CallID: in.CallId, WorkspaceID: in.WorkspaceId, RelativePath: "."}
		out, err := workspacect.New(service).Inspect(ctx, input)
		if err != nil {
			return connectorVerificationOutcome(nil, err)
		}
		if out == nil || out.OwnerID != input.OwnerID || out.SessionID != input.SessionID || out.TaskID != input.TaskID || out.TaskEpoch != input.TaskEpoch ||
			out.ParticipantID != input.ParticipantID || out.TurnID != input.TurnID || out.Generation != input.Generation || out.CallID != input.CallID ||
			out.WorkspaceID != input.WorkspaceID || out.RelativePath != "." || out.Scope != "subtree" {
			return connectorVerificationOutcome(nil, workspacect.StoreUnavailable())
		}
		observed := port.ConnectorVerification{Host: slot.Host(), Binding: lease.Binding(), ChallengeDigest: digest,
			WorkspaceID: out.WorkspaceID, CallID: out.CallID, EntryCount: 0, Truncated: false}
		if err = owner.RecordVerification(ctx, digest, observed); err != nil {
			return connectorVerificationOutcome(nil, err)
		}
		state, err := connectorVerificationState(ctx, owner, slot.Binding(), slot.Execution(), lease)
		return connectorVerificationOutcome(state, err)
	}}
}

func (s *computerConnector) verificationObservationMethod() desktop.Method {
	return s.verificationObservationMethodFor(nil)
}

// The trusted desktop host observes its current slot. A connector socket must
// remain bound to the exact retained slot that originally published that socket.
// The request is validated before the session's admission.
func (s *computerConnector) verificationObservationMethodFor(expected session.SlotHandle) desktop.Method {
	return desktop.Method{Handle: func(ctx context.Context, request desktop.Request) (*desktop.Outcome, error) {
		if request.OperationID != "" || ipc.ValidateJSON(request.Body) != nil || wire.Validate("ComputerConnectorVerificationQuery", request.Body) != nil {
			return desktop.InvalidRequest()
		}
		var in wire.ComputerConnectorVerificationQuery
		if json.Unmarshal(request.Body, &in) != nil {
			return desktop.InvalidRequest()
		}
		out, err := s.session.ObserveVerification(ctx, session.ObserveVerificationQuery{Slot: expected, Binding: connectordesktop.BindingFromWire(in.Binding), CheckID: in.CheckId})
		if err != nil {
			return connectorVerificationOutcome(nil, err)
		}
		state := out.Disclosure.(*wire.ComputerConnectorVerificationState)
		state.CheckId = out.CheckID
		return connectorVerificationOutcome(state, nil)
	}}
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
	held, _ := lease.(*execution.Lease)
	state, err := connectorVerificationState(ctx, parts.owner, binding, e, held)
	if err != nil {
		return nil, err
	}
	return state, nil
}
