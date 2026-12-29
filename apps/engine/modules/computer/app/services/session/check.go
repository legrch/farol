package session

import (
	"context"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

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

// proofDigest is the digest that names a proof; false where it has none.
func (s *Service[A]) proofDigest(proof *connector.ConnectorVerification) (string, bool) {
	digest, err := s.digests.ProofDigest(*proof)
	return digest, err == nil
}
