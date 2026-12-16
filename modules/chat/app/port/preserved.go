package port

import "context"

// PreservedRecoveryInput is the exact owner selection of one preserved-profile
// recovery. The command supplies Profile from its flags; the JSON carries it
// zero. Its bytes are the preparation's pending intent.
type PreservedRecoveryInput struct {
	Profile             RecoveryProfile
	Selection           PreservedRecoverySelection
	OwnerID, ComputerID string
	AccessDigest        [32]byte
	Mutations           []ComputerOwnerRecord
}

// PreservedHandoffObservation is the held handoff preservation claim's
// observation.
type PreservedHandoffObservation struct {
	Scope                JournalScope
	ParentRoot, ChatRoot JournalRoot
	HeadDigest           [32]byte
	HeadStage            HandoffStage
	Steps                int
	// EmptyHead is copied canonical history for the empty recovery policy. It
	// supplies no live origin and never crosses serialized diagnostics.
	EmptyHead *HandoffHead `json:"-"`
}

// PreservedLifecycleObservation is the held lifecycle preservation claim's
// observation. Its counts cover the current snapshot scope only.
type PreservedLifecycleObservation struct {
	Scope                            JournalScope
	Root                             JournalRoot
	SnapshotDigest                   [32]byte
	WriteCount, TurnCount, PlanCount int
	Incarnations                     []string
	Retirement                       *RecoveryLifecycleRetirement
}

// PreservedResultsObservation is the held results preservation claim's
// observation.
type PreservedResultsObservation struct {
	Scope                       JournalScope
	Root, StorageRoot           JournalRoot
	ClaimDigest, SnapshotDigest [32]byte
	ResultCount                 int
	Unresolved                  bool
}

// PreservedRecoveryInspection is one composite read-only observation of a
// preserved profile, valid only while its claims are held.
type PreservedRecoveryInspection struct {
	Plan                 PreservedRecoveryPlan
	Computer, Chat, Task RecoveryRoot
	Access               ComputerAccessInspection
	Handoff              PreservedHandoffObservation
	Lifecycle            PreservedLifecycleObservation
	Results              PreservedResultsObservation
	Mutations            *ComputerOwnerInspection
	EmptyMutations       *ComputerEmptyInspection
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
	Handoff(ctx context.Context, profile RecoveryProfile, chat RecoveryRoot, scope JournalScope) (PreservedHandoffClaim, error)
	Lifecycle(ctx context.Context, chat RecoveryRoot, scope JournalScope) (PreservedLifecycleClaim, error)
	Results(ctx context.Context, chat RecoveryRoot, scope JournalScope) (PreservedResultsClaim, error)
	Inspect(ctx context.Context, chat RecoveryRoot) (*RecoveryLifecycleInspection, error)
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
	Capture(ctx context.Context, profile RecoveryProfile, operationID string, chat RecoveryRoot) (PreservedSnapshot, error)
	Namespaces(ctx context.Context, computer, chat, task RecoveryRoot, steps int) error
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
	Verify(ctx context.Context, profile RecoveryProfile, computer, task RecoveryRoot, p *RecoveryPreservation) error
}
