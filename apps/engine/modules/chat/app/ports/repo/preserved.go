package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// PreservedHandoffObservation is the held handoff preservation claim's
// observation.
type PreservedHandoffObservation struct {
	Scope                journal.Scope
	ParentRoot, ChatRoot journal.Root
	HeadDigest           [32]byte
	HeadStage            handoff.Stage
	Steps                int
	// EmptyHead is copied canonical history for the empty recovery policy. It
	// supplies no live origin and never crosses serialized diagnostics.
	EmptyHead *HandoffHead
}

// PreservedLifecycleObservation is the held lifecycle preservation claim's
// observation. Its counts cover the current snapshot scope only.
type PreservedLifecycleObservation struct {
	Scope                            journal.Scope
	Root                             journal.Root
	SnapshotDigest                   [32]byte
	WriteCount, TurnCount, PlanCount int
	Incarnations                     []string
	Retirement                       *RecoveryLifecycleRetirement
}

// PreservedResultsObservation is the held results preservation claim's
// observation.
type PreservedResultsObservation struct {
	Scope                       journal.Scope
	Root, StorageRoot           journal.Root
	ClaimDigest, SnapshotDigest [32]byte
	ResultCount                 int
	Unresolved                  bool
}

// PreservedHandoffClaim holds the original handoff journal for preservation.
type PreservedHandoffClaim interface {
	Observation() (PreservedHandoffObservation, error)
	Verify() error
	Close() error
}

// PreservedLifecycleClaim holds the original lifecycle journal for
// preservation. A nil observation is refused.
type PreservedLifecycleClaim interface {
	Observation() (*PreservedLifecycleObservation, error)
	Verify() error
	Close() error
}

// PreservedResultsClaim holds the original results store for preservation.
type PreservedResultsClaim interface {
	Observation() (PreservedResultsObservation, error)
	Verify() error
	Close() error
}

// PreservedJournals acquires the preservation claims of the original Chat
// journals and reads the lifecycle snapshot without a claim.
type PreservedJournals interface {
	Handoff(ctx context.Context, profile recovery.RecoveryProfile, chat recovery.RecoveryRoot, scope journal.Scope) (PreservedHandoffClaim, error)
	Lifecycle(ctx context.Context, chat recovery.RecoveryRoot, scope journal.Scope) (PreservedLifecycleClaim, error)
	Results(ctx context.Context, chat recovery.RecoveryRoot, scope journal.Scope) (PreservedResultsClaim, error)
	Inspect(ctx context.Context, chat recovery.RecoveryRoot) (*RecoveryLifecycleInspection, error)
}
