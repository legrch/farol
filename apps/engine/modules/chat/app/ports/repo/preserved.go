package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// PreservedHandoffClaim holds the original handoff journal for preservation.
type PreservedHandoffClaim interface {
	Observation() (recovery.PreservedHandoffObservation, error)
	Verify() error
	Close() error
}

// PreservedLifecycleClaim holds the original lifecycle journal for
// preservation. A nil observation is refused.
type PreservedLifecycleClaim interface {
	Observation() (*recovery.PreservedLifecycleObservation, error)
	Verify() error
	Close() error
}

// PreservedResultsClaim holds the original results store for preservation.
type PreservedResultsClaim interface {
	Observation() (recovery.PreservedResultsObservation, error)
	Verify() error
	Close() error
}

// PreservedJournals acquires the preservation claims of the original Chat
// journals and reads the lifecycle snapshot without a claim.
type PreservedJournals interface {
	Handoff(ctx context.Context, profile recovery.RecoveryProfile, chat recovery.RecoveryRoot, scope journal.Scope) (PreservedHandoffClaim, error)
	Lifecycle(ctx context.Context, chat recovery.RecoveryRoot, scope journal.Scope) (PreservedLifecycleClaim, error)
	Results(ctx context.Context, chat recovery.RecoveryRoot, scope journal.Scope) (PreservedResultsClaim, error)
	Inspect(ctx context.Context, chat recovery.RecoveryRoot) (*recovery.LifecycleInspection, error)
}
