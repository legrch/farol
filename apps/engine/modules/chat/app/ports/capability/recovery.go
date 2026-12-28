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

// EmptyRecoveryObservation is supplied only by bounded canonical inspectors
// while their existing claims remain held. No prompt, result or handle crosses
// this boundary. Process closure and unrelated owner settlement belong to the
// enclosing trusted maintenance guard, not these journal projections.
type EmptyRecoveryObservation struct {
	Head                            domainhandoff.Head
	Scope                           journal.Scope
	Root                            journal.Root
	LifecycleDigest                 [32]byte
	Incarnations                    []string
	WriteCount, TurnCount           int
	RetirementPresent               bool
	ResultsRoot, ResultsStorageRoot journal.Root
	ResultCount                     int
}

// InterruptedRetirementSelection pins the original empty retirement whose host
// ACK is known but whose terminal outcome remains unknown. It grants no retry,
// terminal observation, restored owner or CleanRetirement proof.
type InterruptedRetirementSelection struct {
	domainrecovery.EmptyRecoverySelection
	OriginalHandoffID string
	ExpectedACKDigest [32]byte
}

// InterruptedRetirementObservation comes from canonical bounded inspectors
// while their existing claims remain held. Retirement is a copied persisted
// write, never a live-owner proof. Enclosing composition owns process closure,
// Computer settlement and preservation of the complete old unknown storage.
type InterruptedRetirementObservation struct {
	EmptyRecoveryObservation
	Retirement *journal.RetirementWrite
}

// RecoveryRetirement retires a fresh lifecycle owner.
type RecoveryRetirement interface {
	Retire(ctx context.Context, scope journal.Scope, gate owner.Gate, journal repo.Journal) (repo.CleanRetirement, error)
}

// InterruptedRecoveryPlanner selects the plan of an interrupted retirement.
type InterruptedRecoveryPlanner interface {
	Select(InterruptedRetirementSelection, InterruptedRetirementObservation, EmptyRecoveryRecordValidator) (*domainrecovery.EmptyRecoveryPlan, error)
}

// EmptyRecoveryPlanner selects the plan of a consumed empty Chat.
type EmptyRecoveryPlanner interface {
	Select(domainrecovery.EmptyRecoverySelection, EmptyRecoveryObservation, EmptyRecoveryRecordValidator) (*domainrecovery.EmptyRecoveryPlan, error)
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
