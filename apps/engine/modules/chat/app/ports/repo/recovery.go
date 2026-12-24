package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// RecoveryHandoffObservation is the held handoff claim's observation.
type RecoveryHandoffObservation struct {
	Head  *HandoffHead
	Steps int
}

// RecoveryLifecycleObservation is the held lifecycle claim's observation.
type RecoveryLifecycleObservation struct {
	Scope          journal.Scope
	Root           journal.Root
	SnapshotDigest [32]byte
	Revision       uint64
	Incarnations   []string
	Retirement     *journal.RetirementWrite
}

// RecoveryResultsObservation is the held results claim's observation.
type RecoveryResultsObservation struct {
	Scope             journal.Scope
	Root, StorageRoot journal.Root
	ClaimDigest       [32]byte
	ResultCount       int
}

// RecoveryLifecycleInspection is one read-only lifecycle snapshot.
type RecoveryLifecycleInspection struct {
	Scope                 journal.Scope
	Root                  journal.Root
	SnapshotDigest        [32]byte
	Version               int
	WriteCount, TurnCount int
	PlanCount             int
	Incarnations          []string
	Retirement            *RecoveryLifecycleRetirement
}

// RecoveryLifecycleRetirement is a snapshot's recorded retirement.
type RecoveryLifecycleRetirement struct {
	PreviousRevision, Revision uint64
	TurnCount                  int
}

// RecoveryHandoffClaim holds the original handoff journal.
type RecoveryHandoffClaim interface {
	Observation() (RecoveryHandoffObservation, error)
	Verify() error
	Close() error
}

// RecoveryLifecycleClaim holds the original lifecycle journal.
type RecoveryLifecycleClaim interface {
	Observation() (RecoveryLifecycleObservation, error)
	Verify() error
	Close() error
}

// RecoveryResultsClaim holds a results store.
type RecoveryResultsClaim interface {
	Observation() (RecoveryResultsObservation, error)
	Verify() error
	Close() error
}

// RecoveryAcknowledgedClaim holds an acknowledged handoff journal.
type RecoveryAcknowledgedClaim interface {
	Observation() *HandoffHead
	Verify() error
	Close() error
}

// RecoveryJournals acquires the Chat journal claims a recovery holds. Each
// interrupted flag selects the interrupted-retirement inspection.
type RecoveryJournals interface {
	Handoff(ctx context.Context, profile recovery.RecoveryProfile, chat recovery.RecoveryRoot, scope journal.Scope, interrupted bool) (RecoveryHandoffClaim, error)
	Lifecycle(ctx context.Context, chat recovery.RecoveryRoot, scope journal.Scope, interrupted bool) (RecoveryLifecycleClaim, error)
	Results(ctx context.Context, chat recovery.RecoveryRoot, scope journal.Scope) (RecoveryResultsClaim, error)
	Acknowledged(ctx context.Context, profile recovery.RecoveryProfile, chat recovery.RecoveryRoot, expected handoff.Binding, handoffID string) (RecoveryAcknowledgedClaim, error)
	Inspect(ctx context.Context, chat recovery.RecoveryRoot) (*RecoveryLifecycleInspection, error)
}

// RecoveryJournal is a fresh lifecycle journal the recovery owns until Close.
type RecoveryJournal interface {
	Journal
	Close() error
}

// RecoveryHandoffStore is a fresh handoff store the recovery owns until Close.
type RecoveryHandoffStore interface {
	HandoffStore
	Fence(ctx context.Context) error
	Close() error
}

// RecoveryStores creates the fresh Chat owners of a prepared recovery.
type RecoveryStores interface {
	Journal(ctx context.Context, chat recovery.RecoveryRoot) (RecoveryJournal, error)
	Results(ctx context.Context, chat recovery.RecoveryRoot, scope journal.Scope) (interface{ Close() error }, error)
	Handoffs(ctx context.Context, profile recovery.RecoveryProfile, chat recovery.RecoveryRoot) (RecoveryHandoffStore, error)
	Gate() owner.Gate
}
