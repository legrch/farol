package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	domainrecovery "github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// RecoveryRetirement retires a fresh lifecycle owner.
type RecoveryRetirement interface {
	Retire(ctx context.Context, scope journal.Scope, gate owner.Gate, journal repo.Journal) (repo.CleanRetirement, error)
}

// InterruptedRecoveryPlanner selects the plan of an interrupted retirement.
type InterruptedRecoveryPlanner interface {
	Select(domainrecovery.InterruptedRetirementSelection, domainrecovery.InterruptedRetirementObservation, EmptyRecoveryRecordValidator) (*domainrecovery.EmptyRecoveryPlan, error)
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

// ArchivePolicy selects the archive metadata of one preserved Chat from
// observations taken while its claims are held. It performs no effect.
type ArchivePolicy interface {
	// Select plans the preservation of nonempty history.
	Select(domainrecovery.PreservedRecoverySelection, store.PreservedRecoveryObservation) (*domainrecovery.PreservedRecoveryPlan, error)
	// SelectRetiredEmpty plans the preservation of an already retired empty
	// Chat, whose native chain and lifecycle must agree.
	SelectRetiredEmpty(domainrecovery.PreservedRecoverySelection, store.PreservedRecoveryObservation, *domainhandoff.Head, *RecordedEmptyRetirement, EmptyRecoveryRecordValidator) (*domainrecovery.PreservedRecoveryPlan, error)
}
