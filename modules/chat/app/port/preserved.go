package port

import (
	"context"

	"github.com/legrch/farol/modules/chat/domain/handoff"
	"github.com/legrch/farol/modules/chat/domain/journal"
	"github.com/legrch/farol/modules/chat/domain/recovery"
)

// PreservedRecoveryInput is the exact owner selection of one preserved-profile
// recovery. The command supplies Profile from its flags; the JSON carries it
// zero. Its bytes are the preparation's pending intent.
type PreservedRecoveryInput struct {
	Profile             recovery.RecoveryProfile
	Selection           PreservedRecoverySelection
	OwnerID, ComputerID string
	AccessDigest        [32]byte
	Mutations           []recovery.ComputerOwnerRecord
}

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
	EmptyHead *HandoffHead `json:"-"`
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

// PreservedRecoveryInspection is one composite read-only observation of a
// preserved profile, valid only while its claims are held.
type PreservedRecoveryInspection struct {
	Plan                 PreservedRecoveryPlan
	Computer, Chat, Task recovery.RecoveryRoot
	Access               recovery.ComputerAccessInspection
	Handoff              PreservedHandoffObservation
	Lifecycle            PreservedLifecycleObservation
	Results              PreservedResultsObservation
	Mutations            *recovery.ComputerOwnerInspection
	EmptyMutations       *recovery.ComputerEmptyInspection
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

// PreservedSnapshot is the captured inventory of a preserved profile's root,
// its prior archives, its metadata and its Chat. Verify requires it unchanged;
// after a preservation, with the Chat relocated to the archive.
type PreservedSnapshot interface {
	Verify(ctx context.Context, preserved *RecoveryPreservation) error
}

// PreservedInventory captures the preserved profile's inventory and inspects
// the exact namespaces of its three roots.
type PreservedInventory interface {
	Capture(ctx context.Context, profile recovery.RecoveryProfile, operationID string, chat recovery.RecoveryRoot) (PreservedSnapshot, error)
	Namespaces(ctx context.Context, computer, chat, task recovery.RecoveryRoot, steps int) error
}

// PreservedRechecks re-verifies each held original claim and the original
// inventory; Started records that the first preservation effect is about to
// begin.
type PreservedRechecks struct {
	Handoff, Lifecycle, Results, Original func() error
	Started                               func()
}

// PreservedArchive preserves a nonempty Chat and verifies the preserved
// evidence.
type PreservedArchive interface {
	Preserve(ctx context.Context, in PreservedRecoveryInput, v PreservedRecoveryInspection, rechecks PreservedRechecks) (*RecoveryPreservation, error)
	Verify(ctx context.Context, profile recovery.RecoveryProfile, computer, task recovery.RecoveryRoot, p *RecoveryPreservation) error
}
