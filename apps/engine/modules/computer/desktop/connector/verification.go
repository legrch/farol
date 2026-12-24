package connector

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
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

// Disclosure is a slot's wire verification state as the session service
// hands it back. It encodes as exactly that state.
type Disclosure struct {
	state *wire.ComputerConnectorVerificationState
}

// Observed sets the check ID an observation echoes on the state.
func (d Disclosure) Observed(checkID *string) client.VerificationDisclosure {
	d.state.CheckId = checkID
	return d
}

// MarshalJSON encodes the wire state.
func (d Disclosure) MarshalJSON() ([]byte, error) { return json.Marshal(d.state) }

// VerificationState builds the slot's verification state for binding and
// execution e from owner's current proof and passes it through the lease's
// final disclosure.
func VerificationState(ctx context.Context, owner capability.VerificationOwner, binding domain.Binding, e domain.Execution, lease capability.VerificationLease) (Disclosure, error) {
	state, err := verificationState(ctx, owner, binding, e, lease)
	if err != nil {
		return Disclosure{}, err
	}
	return Disclosure{state: state}, nil
}

func verificationState(ctx context.Context, owner capability.VerificationOwner, binding domain.Binding, e domain.Execution, lease capability.VerificationLease) (*wire.ComputerConnectorVerificationState, error) {
	proof, err := owner.CurrentVerification(ctx)
	if err != nil {
		return nil, err
	}
	state := &wire.ComputerConnectorVerificationState{Binding: BindingToWire(binding)}
	// Historical host/socket status IDs are not exposed by default. Only an
	// exact matching query for an ARMED current attempt may carry an ACK.
	if proof != nil {
		call := sha256.Sum256([]byte(proof.CallID))
		var receiptValue any
		receipt := &wire.ComputerConnectorVerificationReceipt{Binding: state.Binding, Execution: ExecutionToWire(e),
			ChallengeSha256: hex.EncodeToString(proof.ChallengeDigest[:]), WorkspaceId: proof.WorkspaceID,
			CallIdSha256: hex.EncodeToString(call[:]), EntryCount: proof.EntryCount, Truncated: proof.Truncated}
		state.Receipt, receiptValue = receipt, receipt
		receiptType := "ComputerConnectorVerificationReceipt"
		if proof.Catalogue {
			if proof.WorkspaceID != "" || proof.EntryCount != 0 || proof.Truncated {
				return nil, workspacect.StoreUnavailable()
			}
			state.Receipt = nil
			state.CatalogueReceipt = &wire.ComputerConnectorCatalogueVerificationReceipt{Binding: state.Binding, Execution: ExecutionToWire(e),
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
		return verificationOutcome(out.Disclosure, nil)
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
		return verificationOutcome(out.Disclosure.Observed(out.CheckID), nil)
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

// Disclose builds the slot's verification state under lease.
func (c *Connector) Disclose(ctx context.Context, parts *Parts, lease capability.VerificationLease, binding domain.Binding, e domain.Execution) (client.VerificationDisclosure, error) {
	state, err := VerificationState(ctx, connectorsvc.Borrow(parts.Owner), binding, e, lease)
	if err != nil {
		return nil, err
	}
	return state, nil
}

// VerificationOwner is the slot's owner as the verification uses it, nil
// without one.
func (c *Connector) VerificationOwner(parts *Parts) capability.VerificationOwner {
	if parts == nil || parts.Owner == nil {
		return nil
	}
	return connectorsvc.Borrow(parts.Owner)
}

// The proof as its digest covers it: every field of the observation, the
// challenge digest as a list of numbers.
type proofRecord struct {
	Host            proofHostRecord    `json:"Host"`
	Binding         proofBindingRecord `json:"Binding"`
	ChallengeDigest [32]byte           `json:"ChallengeDigest"`
	WorkspaceID     string             `json:"WorkspaceID"`
	CallID          string             `json:"CallID"`
	EntryCount      uint32             `json:"EntryCount"`
	Truncated       bool               `json:"Truncated"`
	Catalogue       bool               `json:"Catalogue"`
}
type proofHostRecord struct {
	ProfileID           string `json:"ProfileID"`
	BackendGeneration   string `json:"BackendGeneration"`
	BuildID             string `json:"BuildID"`
	RuntimeID           string `json:"RuntimeID"`
	LaunchDigest        string `json:"LaunchDigest"`
	ConnectorGeneration uint64 `json:"ConnectorGeneration"`
}
type proofBindingRecord struct {
	OwnerID       string `json:"OwnerID"`
	SessionID     string `json:"SessionID"`
	TaskID        string `json:"TaskID"`
	TaskEpoch     uint64 `json:"TaskEpoch"`
	ParticipantID string `json:"ParticipantID"`
	TurnID        string `json:"TurnID"`
}

// ProofDigest is the SHA-256 of one proof's JSON.
func (c *Connector) ProofDigest(proof capability.ConnectorVerification) (string, error) {
	h, b := proof.Host, proof.Binding
	raw, err := json.Marshal(proofRecord{
		Host: proofHostRecord{ProfileID: h.ProfileID, BackendGeneration: h.BackendGeneration, BuildID: h.BuildID,
			RuntimeID: h.RuntimeID, LaunchDigest: h.LaunchDigest, ConnectorGeneration: h.ConnectorGeneration},
		Binding: proofBindingRecord{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch,
			ParticipantID: b.ParticipantID, TurnID: b.TurnID},
		ChallengeDigest: proof.ChallengeDigest, WorkspaceID: proof.WorkspaceID, CallID: proof.CallID,
		EntryCount: proof.EntryCount, Truncated: proof.Truncated, Catalogue: proof.Catalogue,
	})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}
