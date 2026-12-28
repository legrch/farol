package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	domainrecovery "github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// RecoveryRetirement retires a fresh lifecycle owner.
type RecoveryRetirement interface {
	Retire(ctx context.Context, scope journal.Scope, gate owner.Gate, journal repo.Journal) (repo.CleanRetirement, error)
}

// EmptyRecoveryPlanner selects the plan of a consumed empty Chat.
type EmptyRecoveryPlanner interface {
	Select(domainrecovery.EmptyRecoverySelection, domainrecovery.EmptyRecoveryObservation, EmptyRecoveryRecordValidator) (*domainrecovery.EmptyRecoveryPlan, error)
}

// RecordedEmptyRetirement contains independently inspected lifecycle metadata.
// It supplies neither a CleanRetirement handle nor historical host drain.
type RecordedEmptyRetirement struct {
	PreviousRevision, Revision uint64
	TurnCount                  int
}
