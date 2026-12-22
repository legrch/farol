package port

import (
	"context"

	"github.com/legrch/farol/modules/chat/domain/handoff"
	"github.com/legrch/farol/modules/chat/domain/journal"
	"github.com/legrch/farol/modules/chat/domain/owner"
	"github.com/legrch/farol/modules/chat/domain/recovery"
)

// EmptyRecoveryInput is the exact owner selection of one empty-profile
// recovery. The command supplies Profile from its flags; the JSON carries it
// zero.
type EmptyRecoveryInput struct {
	Profile             recovery.RecoveryProfile
	Selection           EmptyRecoverySelection
	OwnerID, ComputerID string
	AccessDigest        [32]byte
	Mutations           []recovery.ComputerSettledRecord
	Interrupted         *InterruptedRecovery               `json:",omitempty"`
	UnacknowledgedDev   bool                               `json:",omitempty"`
	InstalledEmpty      bool                               `json:",omitempty"`
	InstalledPreserved  bool                               `json:",omitempty"`
	Preserved           []recovery.ComputerPreservedRecord `json:",omitempty"`
	// Trusted owner maintenance only; the host verifies its pinned before-boot plan.
	ColdRestartBeforeBootSession string `json:",omitempty"`
}

// InterruptedRecovery selects the interrupted retirement an empty recovery
// completes.
type InterruptedRecovery struct {
	OriginalHandoffID string
	ExpectedACKDigest [32]byte
}

// EmptyRecoveryInspection is one composite read-only observation, valid only
// while its claims are held.
type EmptyRecoveryInspection struct {
	Plan                 EmptyRecoveryPlan
	Computer, Chat, Task recovery.RecoveryRoot
	Access               recovery.ComputerAccessInspection
	Retained             recovery.ComputerSettledInspection
	InterruptedRetained  *recovery.ComputerInterruptedInspection
	EmptyRetained        *recovery.ComputerEmptyInspection
	PreservedRetained    *recovery.ComputerPreservedInspection
	HandoffSteps         int
}

// PreparedEmptyInput selects one prepared empty recovery by its original
// selection, pending intent digest and original handoff steps.
type PreparedEmptyInput struct {
	Original      EmptyRecoveryInput
	PendingSHA    [32]byte
	OriginalSteps int
}

// RecoveryAcknowledgement formats a canonical acknowledgement head. Its JSON is
// the desktop wire's retirement acknowledgement.
type RecoveryAcknowledgement struct {
	HandoffID     string `json:"handoffId"`
	ReceiptDigest string `json:"receiptDigest"`
	AckDigest     string `json:"ackDigest"`
}

// PreparedEmptyInspection is the private diagnostic of one prepared empty
// recovery. Acknowledgement formats the current canonical ACK head only.
type PreparedEmptyInspection struct {
	Schema          string                  `json:"schema"`
	ObserverBuildID string                  `json:"observerBuildId"`
	ProfileID       string                  `json:"profileId"`
	Publication     handoff.Publication     `json:"publication"`
	Acknowledgement RecoveryAcknowledgement `json:"acknowledgement"`
	LifecycleSHA    string                  `json:"lifecycleSHA"`
	ArchiveDigest   string                  `json:"archiveInventoryDigest"`
	NewChatRoot     journal.Root            `json:"newChatRoot"`
}

// RecoveryFile is the exact identity of one preserved entry.
type RecoveryFile struct {
	Device, Inode  uint64
	Mode, OwnerUID uint32
	SHA256         [32]byte
}

// RecoveryPreservation is the evidence of one preserved Chat.
type RecoveryPreservation struct {
	Archive         recovery.RecoveryRoot
	NewChat         recovery.RecoveryRoot
	Files           map[string]RecoveryFile
	PendingDigest   [32]byte
	PendingIdentity RecoveryFile
}

// RecoveryRechecks re-verifies each held original Chat claim.
type RecoveryRechecks struct {
	Handoff, Lifecycle, Results func() error
}

// RecoveryProfiles qualifies the selected profile and judges its spelling.
type RecoveryProfiles interface {
	Valid(recovery.RecoveryProfile) bool
	ValidPath(root string) bool
	Qualify(recovery.RecoveryProfile) (QualifiedRecoveryProfile, error)
}

// QualifiedRecoveryProfile retains one qualified profile until Close.
type QualifiedRecoveryProfile interface {
	Roots() (computer, chat recovery.RecoveryRoot, err error)
	TaskRoot() (recovery.RecoveryRoot, error)
	Close() error
}

// RecoveryNamespaces holds the Task directory and inventories the three roots.
type RecoveryNamespaces interface {
	WithTask(ctx context.Context, task recovery.RecoveryRoot, visit func() error) error
	Namespaces(ctx context.Context, computer, chat, task recovery.RecoveryRoot, steps int) error
}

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

// RecoveryArchive preserves an empty Chat and reads the preserved evidence.
type RecoveryArchive interface {
	Preserve(ctx context.Context, in EmptyRecoveryInput, v EmptyRecoveryInspection, rechecks RecoveryRechecks) (*RecoveryPreservation, error)
	Verify(ctx context.Context, profile recovery.RecoveryProfile, computer, task recovery.RecoveryRoot, p *RecoveryPreservation) error
	Pending(in PreparedEmptyInput) (RecoveryFile, error)
	Archived(ctx context.Context, in PreparedEmptyInput) (map[string]RecoveryFile, error)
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

// RecoveryRetirement retires a fresh lifecycle owner.
type RecoveryRetirement interface {
	Retire(ctx context.Context, scope journal.Scope, gate owner.Gate, journal Journal) (CleanRetirement, error)
}

// RecoveryHandoff captures and acknowledges one handoff publication.
type RecoveryHandoff interface {
	Capture(ctx context.Context, b handoff.Binding, id string, origin CleanRetirement) (*handoff.Publication, error)
	Acknowledge(ctx context.Context, a handoff.ACK) ([32]byte, error)
}

// RecoveryHandoffs opens the handoff owner over a store.
type RecoveryHandoffs interface {
	Open(HandoffStore) (RecoveryHandoff, error)
}

// InterruptedRecoveryPlanner selects the plan of an interrupted retirement.
type InterruptedRecoveryPlanner interface {
	Select(InterruptedRetirementSelection, InterruptedRetirementObservation, EmptyRecoveryRecordValidator) (*EmptyRecoveryPlan, error)
}

// EmptyRecoveryPlanner selects the plan of a consumed empty Chat.
type EmptyRecoveryPlanner interface {
	Select(EmptyRecoverySelection, EmptyRecoveryObservation, EmptyRecoveryRecordValidator) (*EmptyRecoveryPlan, error)
}
