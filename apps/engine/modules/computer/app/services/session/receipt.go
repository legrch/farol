package session

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// disclose builds the slot's verification state from its owner's current proof
// and passes it through the lease's final disclosure, which refuses a state
// that is not within its limits. The state carries no check ID: ObserveStatus
// alone decides whether the query for an armed current attempt is answered with
// one, and an earlier one is never exposed.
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
	sum := sha256.Sum256([]byte(proof.CallID))
	challenge, call := hex.EncodeToString(proof.ChallengeDigest[:]), hex.EncodeToString(sum[:])
	var digest string
	var err error
	if proof.Catalogue {
		receipt := wire.CatalogueReceipt{Binding: state.Binding, Execution: execution, ChallengeSHA256: challenge, CallIDSHA256: call}
		if proof.WorkspaceID != "" || proof.EntryCount != 0 || proof.Truncated || !receipt.Valid() {
			return s.unavailable()
		}
		state.CatalogueReceipt = &receipt
		digest, err = s.digests.CatalogueReceiptDigest(receipt)
	} else {
		receipt := wire.VerificationReceipt{Binding: state.Binding, Execution: execution, ChallengeSHA256: challenge, WorkspaceID: proof.WorkspaceID,
			CallIDSHA256: call, EntryCount: proof.EntryCount, Truncated: proof.Truncated}
		if !receipt.Valid() {
			return s.unavailable()
		}
		state.Receipt = &receipt
		digest, err = s.digests.ReceiptDigest(receipt)
	}
	if err != nil {
		return s.unavailable()
	}
	state.ReceiptSHA256 = &digest
	return nil
}
