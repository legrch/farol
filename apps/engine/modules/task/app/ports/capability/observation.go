package capability

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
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
	Find(ctx context.Context, grant *HandoffGrant, taskID string) (*repoport.Snapshot, error)
	// Operation is Find for an operation.
	Operation(ctx context.Context, grant *HandoffGrant, operationID string) (*repoport.OperationRecord, error)
	// Refresh asks Codex about an unknown outcome and a running turn, and stores
	// what it saw. Observed says that the task is as it is now.
	Refresh(ctx context.Context, grant *HandoffGrant, before *repoport.Snapshot) (now *repoport.Snapshot, observed bool, err error)
	// Reject closes a create that never asked for a turn.
	Reject(ctx context.Context, before repoport.Snapshot) error
	// Sweep closes such creates, then looks at one unfinished task after the one
	// named, under the grant kept from the last look where that still holds.
	Sweep(ctx context.Context, after string, kept *HandoffGrant) (HandoffSwept, error)
}
