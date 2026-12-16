package port

import "context"

// RecoveryProfile is the selected native profile of a closed-profile recovery
// command. Its fields and their JSON spellings are those of the profile
// binding the command parses, so a selection and its pending intent keep their
// exact bytes.
type RecoveryProfile struct {
	ProfileID string
	Root      string
	Device    uint64
	Inode     uint64
}

// RecoveryRoot is one qualified native root of the selected profile.
type RecoveryRoot struct {
	Path      string
	ProfileID string
	Device    uint64
	Inode     uint64
	OwnerUID  uint32
	Mode      uint32
}

// EmptyRecoveryInput is the exact owner selection of one empty-profile
// recovery. The command supplies Profile from its flags; the JSON carries it
// zero.
type EmptyRecoveryInput struct {
	Profile             RecoveryProfile
	Selection           EmptyRecoverySelection
	OwnerID, ComputerID string
	AccessDigest        [32]byte
	Mutations           []ComputerSettledRecord
	Interrupted         *InterruptedRecovery      `json:",omitempty"`
	UnacknowledgedDev   bool                      `json:",omitempty"`
	InstalledEmpty      bool                      `json:",omitempty"`
	InstalledPreserved  bool                      `json:",omitempty"`
	Preserved           []ComputerPreservedRecord `json:",omitempty"`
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
	Computer, Chat, Task RecoveryRoot
	Access               ComputerAccessInspection
	Retained             ComputerSettledInspection
	InterruptedRetained  *ComputerInterruptedInspection
	EmptyRetained        *ComputerEmptyInspection
	PreservedRetained    *ComputerPreservedInspection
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
	Publication     HandoffPublication      `json:"publication"`
	Acknowledgement RecoveryAcknowledgement `json:"acknowledgement"`
	LifecycleSHA    string                  `json:"lifecycleSHA"`
	ArchiveDigest   string                  `json:"archiveInventoryDigest"`
	NewChatRoot     JournalRoot             `json:"newChatRoot"`
}

// RecoveryFile is the exact identity of one preserved entry.
type RecoveryFile struct {
	Device, Inode  uint64
	Mode, OwnerUID uint32
	SHA256         [32]byte
}

// RecoveryPreservation is the evidence of one preserved Chat.
type RecoveryPreservation struct {
	Archive         RecoveryRoot
	NewChat         RecoveryRoot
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
	Valid(RecoveryProfile) bool
	ValidPath(root string) bool
	Qualify(RecoveryProfile) (QualifiedRecoveryProfile, error)
}

// QualifiedRecoveryProfile retains one qualified profile until Close.
type QualifiedRecoveryProfile interface {
	Roots() (computer, chat RecoveryRoot, err error)
	TaskRoot() (RecoveryRoot, error)
	Close() error
}

// RecoveryNamespaces holds the Task directory and inventories the three roots.
type RecoveryNamespaces interface {
	WithTask(ctx context.Context, task RecoveryRoot, visit func() error) error
	Namespaces(ctx context.Context, computer, chat, task RecoveryRoot, steps int) error
}

// RecoveryHandoffObservation is the held handoff claim's observation.
type RecoveryHandoffObservation struct {
	Head  *HandoffHead
	Steps int
}

// RecoveryLifecycleObservation is the held lifecycle claim's observation.
type RecoveryLifecycleObservation struct {
	Scope          JournalScope
	Root           JournalRoot
	SnapshotDigest [32]byte
	Revision       uint64
	Incarnations   []string
	Retirement     *RetirementWrite
}

// RecoveryResultsObservation is the held results claim's observation.
type RecoveryResultsObservation struct {
	Scope             JournalScope
	Root, StorageRoot JournalRoot
	ClaimDigest       [32]byte
	ResultCount       int
}

// RecoveryLifecycleInspection is one read-only lifecycle snapshot.
type RecoveryLifecycleInspection struct {
	Scope                 JournalScope
	Root                  JournalRoot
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
	Handoff(ctx context.Context, profile RecoveryProfile, chat RecoveryRoot, scope JournalScope, interrupted bool) (RecoveryHandoffClaim, error)
	Lifecycle(ctx context.Context, chat RecoveryRoot, scope JournalScope, interrupted bool) (RecoveryLifecycleClaim, error)
	Results(ctx context.Context, chat RecoveryRoot, scope JournalScope) (RecoveryResultsClaim, error)
	Acknowledged(ctx context.Context, profile RecoveryProfile, chat RecoveryRoot, expected HandoffBinding, handoffID string) (RecoveryAcknowledgedClaim, error)
	Inspect(ctx context.Context, chat RecoveryRoot) (*RecoveryLifecycleInspection, error)
}

// RecoveryArchive preserves an empty Chat and reads the preserved evidence.
type RecoveryArchive interface {
	Preserve(ctx context.Context, in EmptyRecoveryInput, v EmptyRecoveryInspection, rechecks RecoveryRechecks) (*RecoveryPreservation, error)
	Verify(ctx context.Context, profile RecoveryProfile, computer, task RecoveryRoot, p *RecoveryPreservation) error
	Pending(in PreparedEmptyInput) (RecoveryFile, error)
	Archived(ctx context.Context, in PreparedEmptyInput) (map[string]RecoveryFile, error)
}

// RecoveryJournal is a fresh lifecycle journal the recovery owns until Close.
type RecoveryJournal interface {
	Journal
	Close() error
}

// RecoveryHandoffStore is a fresh handoff store the recovery owns until Close.
// Deliver clears the pending-delivery barrier of the Terminated head this
// store published, after the host confirmed the reply in time; head is that
// exact durable head. Until then every other owner of the store refuses it as
// unknown. A failed Deliver leaves it unknown and is never retried.
type RecoveryHandoffStore interface {
	HandoffStore
	Fence(ctx context.Context) error
	Deliver(ctx context.Context, head [32]byte) error
	Close() error
}

// RecoveryStores creates the fresh Chat owners of a prepared recovery.
type RecoveryStores interface {
	Journal(ctx context.Context, chat RecoveryRoot) (RecoveryJournal, error)
	Results(ctx context.Context, chat RecoveryRoot, scope JournalScope) (interface{ Close() error }, error)
	Handoffs(ctx context.Context, profile RecoveryProfile, chat RecoveryRoot) (RecoveryHandoffStore, error)
	Gate() Gate
}

// RecoveryRetirement retires a fresh lifecycle owner.
type RecoveryRetirement interface {
	Retire(ctx context.Context, scope JournalScope, gate Gate, journal Journal) (CleanRetirement, error)
}

// RecoveryHandoff captures and acknowledges one handoff publication.
type RecoveryHandoff interface {
	Capture(ctx context.Context, b HandoffBinding, id string, origin CleanRetirement) (*HandoffPublication, error)
	Acknowledge(ctx context.Context, a HandoffACK) ([32]byte, error)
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
