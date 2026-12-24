package repo

import (
	"context"

	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/receipt"
)

// VerificationReceipt is the private file of the connector's verification
// receipt in one launch root. One store holds it for every owner: the desktop's
// calls, a drain of the authority and a start. A failure that may have removed
// the file is unknown, never refused.
type VerificationReceipt interface {
	// Read answers nil where there is none. It creates and repairs nothing, and
	// an unreadable or foreign file is an error.
	Read() (*receipt.Receipt, error)
	// Clear removes a private receipt file, whatever it holds; none is no error.
	Clear(ctx context.Context) error
	// Remove removes a readable receipt once and reads it back absent; the answer
	// certifies exactly that.
	Remove(ctx context.Context, parentOperationID, effectID string) (journal.Removal, error)
}
