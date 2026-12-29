package session

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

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
	if !proof.Answers(scope) {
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
