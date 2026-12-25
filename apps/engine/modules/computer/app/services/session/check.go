package session

import (
	"context"
	"encoding/hex"
	"errors"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// The connection-check operations act on the current slot. Its check state
// is transient original-runtime dispatch right: only a durable C8 dispatch
// arms it, and a restart cannot reconstruct it. Each operation takes the
// admission once and owns its transition.

// CurrentCheckQuery asks for the current slot's connection-check binding.
type CurrentCheckQuery struct{}

// CurrentCheckResult is a fresh observation of the current slot: its
// binding and original challenge, the Store's computer generation and, when
// the owner holds one, the digest and workspace of its current proof.
// ProofUnconfirmed says that the slot's one verification was begun and gave no
// proof, so this slot will never hold one.
// Cached Settings or renderer state cannot mint it.
type CurrentCheckResult struct {
	Binding            connector.Binding
	ComputerGeneration string
	ChallengeDigest    string
	ProofCurrent       bool
	ProofUnconfirmed   bool
	ProofDigest        string
	ProofWorkspaceID   string
}

// CurrentCheck observes the current slot for a new connection check. As before
// every new admission the approval is renewed first, where the owner's settings
// still grant it: an approval that ran out while nothing was asked is no reason to
// refuse a check, and one that was withdrawn is not brought back.
func (s *Service[A]) CurrentCheck(ctx context.Context, _ CurrentCheckQuery) (*CurrentCheckResult, error) {
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.admission.Leave()
	slot := s.current
	owner := s.verificationOwner(slot)
	// The slot is checked before the Store here; Arm and Confirm read the
	// Store first.
	if slot == nil || slot.closing || slot.startupUncertain || owner == nil ||
		slot.challengeDigest == "" || slot.opened.Endpoint.Binding.RuntimeID == "" {
		return nil, s.unavailable()
	}
	if err := s.verifier.RefreshSlotApproval(ctx, slot.attachment); err != nil {
		return nil, err
	}
	generation, ok := s.approvalGeneration(ctx)
	if !ok {
		return nil, s.unavailable()
	}
	out := &CurrentCheckResult{Binding: slot.opened.Endpoint.Binding, ComputerGeneration: generation, ChallengeDigest: slot.challengeDigest}
	proof, err := owner.CurrentVerification(ctx)
	var failure *authority.Failure
	switch {
	case errors.As(err, &failure) && failure.Code == authority.VerificationUnconfirmed:
		out.ProofUnconfirmed = true
	case err != nil:
		// The owner's own failure, unmapped.
		return nil, err
	}
	if proof != nil {
		digest, ok := s.proofDigest(proof)
		if !ok {
			return nil, s.unavailable()
		}
		out.ProofCurrent, out.ProofDigest, out.ProofWorkspaceID = true, digest, proof.WorkspaceID
		if out.ChallengeDigest != hex.EncodeToString(proof.ChallengeDigest[:]) {
			return nil, s.unavailable()
		}
	}
	return out, nil
}

// ArmCheckCommand arms the current slot for one original check after the
// existing protected Access Store confirmed its dispatch intent.
type ArmCheckCommand struct {
	ParentID string
	CheckID  string
	Scope    connector.Scope
}

// ArmCheckResult reports an armed slot.
type ArmCheckResult struct{}

// ArmCheck binds the current slot to one owner check. A Status check
// replaces any earlier expectation with its check ID, unacknowledged and
// unsent; a newer check re-arms the slot, because the Store has already
// settled an earlier one that never confirmed. A Bootstrap check has no
// status nonce and clears the expectation. Both bind the parent, which the
// socket cannot choose by making a status read.
func (s *Service[A]) ArmCheck(ctx context.Context, cmd ArmCheckCommand) (*ArmCheckResult, error) {
	scope := cmd.Scope
	if !connector.ValidScope(scope) || scope.DocumentDigest == "" || cmd.ParentID == "" {
		return nil, s.unavailable()
	}
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.admission.Leave()
	// The Store is read before the slot is checked.
	generation, ok := s.approvalGeneration(ctx)
	if !ok || generation != scope.ComputerGeneration {
		return nil, s.unavailable()
	}
	slot := s.current
	owner := s.verificationOwner(slot)
	if slot == nil || slot.closing || slot.startupUncertain || owner == nil ||
		slot.checkParentID == cmd.ParentID || scope.CheckID != cmd.CheckID ||
		scope.ChallengeDigest != slot.challengeDigest || !scope.SameEndpoint(slot.opened.Endpoint.Binding) {
		return nil, s.unavailable()
	}
	proof, err := owner.CurrentVerification(ctx)
	if err != nil {
		// The owner's own failure, unmapped, as for CurrentCheck.
		return nil, err
	}
	switch scope.Mode {
	case connector.Status:
		if proof == nil || cmd.CheckID == "" || scope.AttachmentDigest == "" {
			return nil, s.unavailable()
		}
		digest, ok := s.proofDigest(proof)
		if !ok || digest != scope.AttachmentDigest || proof.WorkspaceID != scope.WorkspaceID ||
			hex.EncodeToString(proof.ChallengeDigest[:]) != scope.ChallengeDigest {
			return nil, s.unavailable()
		}
		slot.armStatusCheck(cmd.CheckID)
	case connector.Bootstrap:
		if proof != nil || cmd.CheckID != "" || scope.Challenge == "" {
			return nil, s.unavailable()
		}
		slot.armStatusCheck("")
	default:
		return nil, s.unavailable()
	}
	slot.checkParentID, slot.checkScope = cmd.ParentID, scope
	return &ArmCheckResult{}, nil
}

// RecordCheckSendCommand records that the Access Store durably recorded the
// browser's Send for one armed status check.
type RecordCheckSendCommand struct {
	ParentID string
	Scope    connector.Scope
}

// RecordCheckSendResult reports a recorded Send.
type RecordCheckSendResult struct{}

// RecordCheckSend opens the only window in which an argument-free status
// call may acknowledge the armed check: before it, such a call cannot be
// this check's prompt. A Bootstrap check has no status acknowledgement and
// records nothing, without the admission. The Send must name the armed
// parent and the exact scope the check was armed with, every field
// compared, so a Send of another slot's check never opens this window.
func (s *Service[A]) RecordCheckSend(ctx context.Context, cmd RecordCheckSendCommand) (*RecordCheckSendResult, error) {
	scope := cmd.Scope
	if scope.Mode != connector.Status {
		return &RecordCheckSendResult{}, nil
	}
	if !connector.ValidScope(scope) || scope.CheckID == "" || cmd.ParentID == "" {
		return nil, s.unavailable()
	}
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.admission.Leave()
	slot := s.current
	if slot == nil || slot.closing || slot.startupUncertain ||
		slot.checkParentID != cmd.ParentID || slot.expectedStatusCheckID != scope.CheckID ||
		slot.checkScope != scope {
		return nil, s.unavailable()
	}
	slot.statusSendRecorded = true
	return &RecordCheckSendResult{}, nil
}

// ConfirmCheckQuery asks for the Go-side receipt of one original check.
type ConfirmCheckQuery struct {
	ParentID string
	Scope    connector.Scope
}

// ConfirmCheckResult is the correlation digest of the confirmed check.
type ConfirmCheckResult struct {
	Digest string
}

// ConfirmCheck supplies the sole positive Go-side receipt. It must name the
// armed parent and the exact scope the check was armed with, so one mode is
// never confirmed as the other. For Status, a public status call must have
// acknowledged this exact check on this slot's own socket; Bootstrap needs
// the original sealed proof. It changes nothing.
func (s *Service[A]) ConfirmCheck(ctx context.Context, q ConfirmCheckQuery) (*ConfirmCheckResult, error) {
	scope := q.Scope
	if !connector.ValidScope(scope) || scope.DocumentDigest == "" {
		return nil, s.unavailable()
	}
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.admission.Leave()
	// The Store is read before the slot is checked.
	generation, ok := s.approvalGeneration(ctx)
	if !ok || generation != scope.ComputerGeneration {
		return nil, s.unavailable()
	}
	slot := s.current
	if slot == nil || slot.closing || slot.startupUncertain ||
		slot.checkParentID != q.ParentID || slot.checkScope != scope ||
		scope.ChallengeDigest != slot.challengeDigest ||
		!scope.SameEndpoint(slot.opened.Endpoint.Binding) {
		return nil, s.unavailable()
	}
	owner := s.verificationOwner(slot)
	if owner == nil {
		return nil, s.unavailable()
	}
	proof, err := owner.CurrentVerification(ctx)
	// Unlike CurrentCheck and ArmCheck, the owner's failure is mapped here.
	if err != nil || proof == nil {
		return nil, s.unavailable()
	}
	if proof.WorkspaceID != scope.WorkspaceID || hex.EncodeToString(proof.ChallengeDigest[:]) != scope.ChallengeDigest {
		return nil, s.unavailable()
	}
	digest, ok := s.proofDigest(proof)
	if !ok {
		return nil, s.unavailable()
	}
	switch scope.Mode {
	case connector.Status:
		if digest != scope.AttachmentDigest || scope.CheckID == "" ||
			scope.CheckID != slot.expectedStatusCheckID || scope.CheckID != slot.statusCheckID {
			return nil, s.unavailable()
		}
	case connector.Bootstrap:
	default:
		return nil, s.unavailable()
	}
	correlation, err := connector.CheckCorrelation(q.ParentID, scope.ScopeDigest, scope.CheckID, digest, slot.opened.Endpoint.Binding.RuntimeID)
	if err != nil {
		return nil, s.unavailable()
	}
	return &ConfirmCheckResult{Digest: correlation}, nil
}

// RetireCheckCommand retires one original check after VERIFIED was durably
// published.
type RetireCheckCommand struct {
	ParentID string
	Scope    connector.Scope
}

// RetireCheckResult reports a retired check.
type RetireCheckResult struct{}

// RetireCheck is the trusted application owner's callback after VERIFIED
// was durably published. No socket, observation, timeout or UNKNOWN path can
// retire this expectation. The request is looked at only under the
// admission.
func (s *Service[A]) RetireCheck(ctx context.Context, cmd RetireCheckCommand) (*RetireCheckResult, error) {
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.admission.Leave()
	slot := s.current
	// A closing or uncertain slot retires too, and only the runtime and
	// backend generation of the binding are compared.
	if slot == nil || slot.checkParentID != cmd.ParentID ||
		slot.opened.Endpoint.Binding.RuntimeID != cmd.Scope.RuntimeID ||
		slot.opened.Endpoint.Binding.BackendGeneration != cmd.Scope.BackendGeneration ||
		slot.expectedStatusCheckID != cmd.Scope.CheckID {
		return nil, s.unavailable()
	}
	slot.armStatusCheck("")
	slot.checkParentID, slot.checkScope = "", connector.Scope{}
	return &RetireCheckResult{}, nil
}

// armStatusCheck expects checkID, none when empty, unacknowledged and with
// no recorded Send.
func (s *Slot[A]) armStatusCheck(checkID string) {
	s.expectedStatusCheckID = checkID
	s.statusCheckID = ""
	s.statusSendRecorded = false
}

// verificationOwner is the slot's verification owner, nil without a slot,
// a Verifier or an owner.
func (s *Service[A]) verificationOwner(slot *Slot[A]) capability.VerificationOwner {
	if slot == nil || s.verifier == nil {
		return nil
	}
	return s.verifier.VerificationOwner(slot.attachment)
}

// approvalGeneration is the Store's computer generation in decimal; false
// when the Store fails, has no approval or is not composed.
func (s *Service[A]) approvalGeneration(ctx context.Context) (string, bool) {
	if s.checks == nil {
		return "", false
	}
	generation, present, err := s.checks.ApprovalGeneration(ctx)
	if err != nil || !present {
		return "", false
	}
	return strconv.FormatUint(generation, 10), true
}

// proofDigest is the verifier's digest of a proof. A proof comes only from a
// slot's owner, so the verifier that gave the owner is there.
func (s *Service[A]) proofDigest(proof *capability.ConnectorVerification) (string, bool) {
	digest, err := s.verifier.ProofDigest(*proof)
	return digest, err == nil
}
