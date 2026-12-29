package session

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/verification"
)

// disclose builds the slot's verification state from its owner's current proof
// and passes it through the lease's final disclosure, which refuses a state
// that is not within its limits. The state carries no check ID.
func (s *Service[A]) disclose(ctx context.Context, slot *Slot[A], lease capability.VerificationLease) (wire.VerificationState, error) {
	owner := s.verificationOwner(slot)
	if owner == nil {
		return wire.VerificationState{}, s.unavailable()
	}
	proof, err := owner.CurrentVerification(ctx)
	if err != nil {
		return wire.VerificationState{}, err
	}
	state := wire.VerificationState{Binding: slot.opened.Endpoint.Binding}
	if proof != nil {
		if err := s.receipt(&state, slot.opened.Execution, *proof); err != nil {
			return wire.VerificationState{}, err
		}
	}
	// One operation lease encloses the final disclosure after the owner's
	// observation. The owner is not reentered from this snapshot callback.
	if err := lease.WithSnapshot(ctx, slot.opened.Execution.ParticipantID, func(port.AccessSnapshot) error {
		if !state.Valid() {
			return s.unavailable()
		}
		return nil
	}); err != nil {
		return wire.VerificationState{}, err
	}
	return state, nil
}

// receipt puts the receipt of proof and its digest on state. A catalogue proof
// that names what a workspace's does is refused.
func (s *Service[A]) receipt(state *wire.VerificationState, execution wire.Execution, proof connector.ConnectorVerification) error {
	if !verification.Attach(state, execution, proof) {
		return s.unavailable()
	}
	var digest string
	var err error
	if proof.Catalogue {
		digest, err = s.digests.CatalogueReceiptDigest(*state.CatalogueReceipt)
	} else {
		digest, err = s.digests.ReceiptDigest(*state.Receipt)
	}
	if err != nil {
		return s.unavailable()
	}
	state.ReceiptSHA256 = &digest
	return nil
}

// verificationOwner is the slot's verification owner, nil without a slot,
// a Verifier or an owner.
func (s *Service[A]) verificationOwner(slot *Slot[A]) capability.VerificationOwner {
	if slot == nil || s.verifier == nil {
		return nil
	}
	return s.verifier.VerificationOwner(slot.attachment)
}
