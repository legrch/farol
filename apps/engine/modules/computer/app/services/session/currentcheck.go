package session

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// CurrentCheckQuery asks for the current slot's connection-check binding.
type CurrentCheckQuery struct{}

// CurrentCheckResult is a fresh observation of the current slot: its
// binding and original challenge, the Store's computer generation and, when
// the owner holds one, the digest and workspace of its current proof.
// ProofUnconfirmed says that the slot's one verification was begun and gave no
// proof, so this slot will never hold one.
// Cached Settings or renderer state cannot mint it.
type CurrentCheckResult struct {
	Binding            wire.Binding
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
		if !proof.Challenged(out.ChallengeDigest) {
			return nil, s.unavailable()
		}
	}
	return out, nil
}
