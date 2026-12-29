// Package verification derives slot receipts from the current proof.
package verification

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// Attach rejects a catalogue proof that claims workspace facts.
func Attach(state *wire.VerificationState, execution wire.Execution, proof connector.ConnectorVerification) bool {
	sum := sha256.Sum256([]byte(proof.CallID))
	challenge, call := hex.EncodeToString(proof.ChallengeDigest[:]), hex.EncodeToString(sum[:])
	if proof.Catalogue {
		receipt := wire.CatalogueReceipt{Binding: state.Binding, Execution: execution, ChallengeSHA256: challenge, CallIDSHA256: call}
		if proof.WorkspaceID != "" || proof.EntryCount != 0 || proof.Truncated || !receipt.Valid() {
			return false
		}
		state.CatalogueReceipt = &receipt
	} else {
		receipt := wire.VerificationReceipt{Binding: state.Binding, Execution: execution, ChallengeSHA256: challenge, WorkspaceID: proof.WorkspaceID,
			CallIDSHA256: call, EntryCount: proof.EntryCount, Truncated: proof.Truncated}
		if !receipt.Valid() {
			return false
		}
		state.Receipt = &receipt
	}

	return true
}
