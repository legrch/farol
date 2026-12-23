package repo

import (
	"context"

	journal "github.com/legrch/farol/modules/computer/domain/journal"
)

// VerificationReceipt is the private file of the connector's verification
// receipt.
type VerificationReceipt interface {
	// Remove removes it once and reads it back absent; the answer certifies
	// exactly that. Any failure leaves unknown whether it is there.
	Remove(ctx context.Context, parentOperationID, effectID string) (journal.Removal, error)
}
