package boot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"

	connectorsvc "github.com/legrch/farol/modules/computer/app/services/connector"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	check "github.com/legrch/farol/modules/computer/domain/connector"
)

// CurrentConnectionCheck is a fresh Go verification-owner observation. It
// provides only matching runtime/proof values; cached Settings/renderer state
// cannot mint an already-verified Go challenge receipt.
func (s *computerConnector) CurrentConnectionCheck(ctx context.Context) (connectorsvc.ConnectionCheckBinding, error) {
	var out connectorsvc.ConnectionCheckBinding
	scope, err := s.enter(ctx)
	if err != nil {
		return out, err
	}
	defer scope.Leave()
	slot := scope.Current()
	if slot == nil || slot.Closing() || slot.StartupUncertain() || slot.Attachment().owner == nil ||
		slot.ChallengeDigest() == "" || slot.Opened().Endpoint.Binding.RuntimeID == "" {
		return out, workspacect.StoreUnavailable()
	}
	status, err := s.root.store.Status(ctx)
	if err != nil || !status.ApprovalPresent {
		return out, workspacect.StoreUnavailable()
	}
	b := slot.Opened().Endpoint.Binding
	out = connectorsvc.ConnectionCheckBinding{
		BuildID: b.BuildID, BackendGeneration: b.BackendGeneration,
		RuntimeID: b.RuntimeID, ConnectorGeneration: b.ConnectorGeneration,
		ComputerGeneration: strconv.FormatUint(status.Generation, 10),
		ChallengeDigest:    slot.ChallengeDigest(),
	}
	proof, err := slot.Attachment().owner.CurrentVerification(ctx)
	if err != nil {
		return connectorsvc.ConnectionCheckBinding{}, err
	}
	if proof != nil {
		raw, e := json.Marshal(proof)
		if e != nil {
			return connectorsvc.ConnectionCheckBinding{}, workspacect.StoreUnavailable()
		}
		sum := sha256.Sum256(raw)
		out.ProofCurrent = true
		out.ProofDigest = hex.EncodeToString(sum[:])
		out.ProofWorkspaceID = proof.WorkspaceID
		if out.ChallengeDigest != hex.EncodeToString(proof.ChallengeDigest[:]) {
			return connectorsvc.ConnectionCheckBinding{}, workspacect.StoreUnavailable()
		}
	}
	return out, nil
}

// ArmOriginalStatusCheck is invoked once per owner check, after the *existing
// protected* Access Store confirmed that check's original dispatch intent; a
// newer check re-arms the slot. The socket cannot arm this ID by making a
// status read. Bootstrap arms the parent without a status nonce and preserves
// the old one-shot challenge verification owner.
func (s *computerConnector) ArmOriginalStatusCheck(ctx context.Context, parentID, checkID string, scope check.Scope) error {
	if !check.ValidScope(scope) || scope.DocumentDigest == "" || parentID == "" {
		return workspacect.StoreUnavailable()
	}
	admitted, err := s.enter(ctx)
	if err != nil {
		return err
	}
	defer admitted.Leave()
	status, err := s.root.store.Status(ctx)
	if err != nil || !status.ApprovalPresent || strconv.FormatUint(status.Generation, 10) != scope.ComputerGeneration {
		return workspacect.StoreUnavailable()
	}
	slot := admitted.Current()
	// A newer owner check replaces an earlier one that never confirmed in this
	// slot; the Store has already settled that earlier record as unknown.
	if slot == nil || slot.Closing() || slot.StartupUncertain() || slot.Attachment().owner == nil ||
		slot.CheckParentID() == parentID || scope.CheckID != checkID ||
		scope.ChallengeDigest != slot.ChallengeDigest() {
		return workspacect.StoreUnavailable()
	}
	b := slot.Opened().Endpoint.Binding
	if b.BuildID != scope.BuildID || b.BackendGeneration != scope.BackendGeneration ||
		b.RuntimeID != scope.RuntimeID || b.ConnectorGeneration != scope.ConnectorGeneration {
		return workspacect.StoreUnavailable()
	}
	proof, err := slot.Attachment().owner.CurrentVerification(ctx)
	if err != nil {
		return err
	}
	if scope.Mode == check.Status {
		if proof == nil || checkID == "" || scope.AttachmentDigest == "" {
			return workspacect.StoreUnavailable()
		}
		raw, e := json.Marshal(proof)
		if e != nil {
			return workspacect.StoreUnavailable()
		}
		sum := sha256.Sum256(raw)
		if hex.EncodeToString(sum[:]) != scope.AttachmentDigest ||
			proof.WorkspaceID != scope.WorkspaceID ||
			hex.EncodeToString(proof.ChallengeDigest[:]) != scope.ChallengeDigest {
			return workspacect.StoreUnavailable()
		}
		admitted.ArmStatusCheck(checkID)
	} else if scope.Mode == check.Bootstrap {
		if proof != nil || checkID != "" || scope.Challenge == "" {
			return workspacect.StoreUnavailable()
		}
	} else {
		return workspacect.StoreUnavailable()
	}
	if scope.Mode == check.Bootstrap {
		admitted.ResetStatusCheck()
	}
	// This is a transient original-runtime dispatch right. Restart cannot
	// reconstruct it from the durable record or repeat the source Send.
	admitted.BindCheckParent(parentID)
	return nil
}

// RecordOriginalStatusSend is invoked only after the Access Store durably
// recorded that the browser clicked Send for this exact armed status check.
// Before it, an argument-free status call cannot be this check's prompt: it
// opens the only window in which such a call may acknowledge the check.
// Bootstrap has no status acknowledgement and records nothing.
func (s *computerConnector) RecordOriginalStatusSend(ctx context.Context, parentID string, scope check.Scope) error {
	if scope.Mode != check.Status {
		return nil
	}
	if !check.ValidScope(scope) || scope.CheckID == "" || parentID == "" {
		return workspacect.StoreUnavailable()
	}
	admitted, err := s.enter(ctx)
	if err != nil {
		return err
	}
	defer admitted.Leave()
	slot := admitted.Current()
	if slot == nil || slot.Closing() || slot.StartupUncertain() ||
		slot.CheckParentID() != parentID || slot.ExpectedStatusCheckID() != scope.CheckID {
		return workspacect.StoreUnavailable()
	}
	admitted.RecordStatusSend()
	return nil
}

// ConfirmOriginalConnectionCheck supplies the sole positive Go-side receipt.
// For status, a public MCP computer_connection_status call must have reached
// this exact socket and current Go slot: either with this check's exact ID,
// or argument-free after this check's own Send was durably recorded.
// Bootstrap retains the original sealed challenge/List or empty Catalogue.
func (s *computerConnector) ConfirmOriginalConnectionCheck(ctx context.Context, parentID string, scope check.Scope) (string, error) {
	if !check.ValidScope(scope) || scope.DocumentDigest == "" {
		return "", workspacect.StoreUnavailable()
	}
	admitted, err := s.enter(ctx)
	if err != nil {
		return "", err
	}
	defer admitted.Leave()
	status, err := s.root.store.Status(ctx)
	if err != nil || !status.ApprovalPresent || strconv.FormatUint(status.Generation, 10) != scope.ComputerGeneration {
		return "", workspacect.StoreUnavailable()
	}
	slot := admitted.Current()
	if slot == nil || slot.Closing() || slot.StartupUncertain() ||
		slot.CheckParentID() != parentID || scope.ChallengeDigest != slot.ChallengeDigest() {
		return "", workspacect.StoreUnavailable()
	}
	b := slot.Opened().Endpoint.Binding
	if b.BuildID != scope.BuildID || b.BackendGeneration != scope.BackendGeneration ||
		b.RuntimeID != scope.RuntimeID || b.ConnectorGeneration != scope.ConnectorGeneration {
		return "", workspacect.StoreUnavailable()
	}
	proof, err := slot.Attachment().owner.CurrentVerification(ctx)
	if err != nil || proof == nil {
		return "", workspacect.StoreUnavailable()
	}
	if proof.WorkspaceID != scope.WorkspaceID ||
		hex.EncodeToString(proof.ChallengeDigest[:]) != scope.ChallengeDigest {
		return "", workspacect.StoreUnavailable()
	}
	if scope.Mode == check.Status {
		raw, e := json.Marshal(proof)
		if e != nil {
			return "", workspacect.StoreUnavailable()
		}
		d := sha256.Sum256(raw)
		if hex.EncodeToString(d[:]) != scope.AttachmentDigest ||
			scope.CheckID == "" || scope.CheckID != slot.ExpectedStatusCheckID() ||
			scope.CheckID != slot.StatusCheckID() {
			return "", workspacect.StoreUnavailable()
		}
	} else if scope.Mode != check.Bootstrap {
		return "", workspacect.StoreUnavailable()
	}
	proofRaw, err := json.Marshal(proof)
	if err != nil {
		return "", workspacect.StoreUnavailable()
	}
	proofDigest := sha256.Sum256(proofRaw)
	correlation := struct {
		ParentID      string `json:"parentOperationId"`
		ScopeDigest   string `json:"scopeDigest"`
		CheckID       string `json:"checkId"`
		GoProofDigest string `json:"goProofDigest"`
		RuntimeID     string `json:"runtimeId"`
	}{
		parentID, scope.ScopeDigest, scope.CheckID,
		hex.EncodeToString(proofDigest[:]), b.RuntimeID,
	}
	raw, err := json.Marshal(correlation)
	if err != nil {
		return "", workspacect.StoreUnavailable()
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// Trusted application-owner callback only, after VERIFIED was durably published.
// No socket, observation, timeout or UNKNOWN path can retire this expectation.
func (s *computerConnector) RetireOriginalConnectionCheck(ctx context.Context, parentID string, scope check.Scope) error {
	admitted, err := s.enter(ctx)
	if err != nil {
		return err
	}
	defer admitted.Leave()
	slot := admitted.Current()
	if slot == nil || slot.CheckParentID() != parentID || slot.Opened().Endpoint.Binding.RuntimeID != scope.RuntimeID ||
		slot.Opened().Endpoint.Binding.BackendGeneration != scope.BackendGeneration || slot.ExpectedStatusCheckID() != scope.CheckID {
		return workspacect.StoreUnavailable()
	}
	admitted.RetireCheck()
	return nil
}
