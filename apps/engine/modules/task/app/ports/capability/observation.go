package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
)

// HandoffSwept is what one look of the reader came to. Unfinished also covers a
// busy turnstile, which only a later look can tell. Last is the task looked at,
// and Grant the grant to keep for the next look.
type HandoffSwept struct {
	Unfinished bool
	Last       string
	Grant      *HandoffGrant
}

// HandoffObservation looks at stored tasks. The caller of Refresh holds the
// lifetime's turnstile.
type HandoffObservation interface {
	// Find reads a task the grant shows. A hidden one answers as one that never was.
	Find(ctx context.Context, grant *HandoffGrant, taskID string) (*repo.Snapshot, error)
	// Operation is Find for an operation.
	Operation(ctx context.Context, grant *HandoffGrant, operationID string) (*repo.OperationRecord, error)
	// Refresh asks Codex about an unknown outcome and a running turn, and stores
	// what it saw. Observed says that the task is as it is now.
	Refresh(ctx context.Context, grant *HandoffGrant, before *repo.Snapshot) (now *repo.Snapshot, observed bool, err error)
	// Reject closes a create that never asked for a turn.
	Reject(ctx context.Context, before repo.Snapshot) error
	// Sweep closes such creates, then looks at one unfinished task after the one
	// named, under the grant kept from the last look where that still holds.
	Sweep(ctx context.Context, after string, kept *HandoffGrant) (HandoffSwept, error)
}
