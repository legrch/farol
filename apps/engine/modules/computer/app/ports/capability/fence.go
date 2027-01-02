package capability

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// ExecutionFence admits one call of a member beside no summary-only phase.
type ExecutionFence interface {
	// Admit holds the fence open until the lock is released. giveWay, where set,
	// says that the call only reads: it is called with the reason when someone
	// takes the fence alone, and the call has to end then.
	Admit(ctx context.Context, giveWay func(why error)) (repoport.FenceLock, error)
}
