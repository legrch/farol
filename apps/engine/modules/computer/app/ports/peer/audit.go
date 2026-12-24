package peer

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// ProcessEnds reads how a process ended from its owner. It starts nothing. An
// owner that has not observed the end answers false.
type ProcessEnds interface {
	ProcessEnd(ctx context.Context, reference audit.Reference) (audit.Fact, bool)
}
