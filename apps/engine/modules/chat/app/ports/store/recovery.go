package store

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// EmptyRecoveryInput is the exact owner selection of one empty-profile
// recovery. The command supplies Profile from its flags; the decoded selection
// carries it zero.
type EmptyRecoveryInput struct {
	Profile             recovery.RecoveryProfile
	Selection           EmptyRecoverySelection
	OwnerID, ComputerID string
	AccessDigest        [32]byte
	Mutations           []recovery.ComputerSettledRecord
	Interrupted         *InterruptedRecovery
	UnacknowledgedDev   bool
	InstalledEmpty      bool
	InstalledPreserved  bool
	Preserved           []recovery.ComputerPreservedRecord
	// Trusted owner maintenance only; the host verifies its pinned before-boot plan.
	ColdRestartBeforeBootSession string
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

// RecoveryAcknowledgement formats a canonical acknowledgement head: the values
// of the desktop wire's retirement acknowledgement.
type RecoveryAcknowledgement struct {
	HandoffID     string
	ReceiptDigest string
	AckDigest     string
}

// PreparedEmptyInspection is the private diagnostic of one prepared empty
// recovery. Acknowledgement formats the current canonical ACK head only.
type PreparedEmptyInspection struct {
	Schema          string
	ObserverBuildID string
	ProfileID       string
	Publication     handoff.Publication
	Acknowledgement RecoveryAcknowledgement
	LifecycleSHA    string
	ArchiveDigest   string
	NewChatRoot     journal.Root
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

// PreparedDigests computes the digests a prepared inspection compares and
// reports.
type PreparedDigests interface {
	// RecordDigest is the canonical digest of one handoff head record.
	RecordDigest(handoff.Record) ([32]byte, error)
	// FilesDigest binds a complete archive inventory, independent of order.
	FilesDigest(map[string]RecoveryFile) ([32]byte, error)
}

// RecoveryArchive preserves an empty Chat and reads the preserved evidence.
type RecoveryArchive interface {
	PreparedDigests
	Preserve(ctx context.Context, in EmptyRecoveryInput, v EmptyRecoveryInspection, rechecks RecoveryRechecks) (*RecoveryPreservation, error)
	Verify(ctx context.Context, profile recovery.RecoveryProfile, computer, task recovery.RecoveryRoot, p *RecoveryPreservation) error
	Pending(in PreparedEmptyInput) (RecoveryFile, error)
	Archived(ctx context.Context, in PreparedEmptyInput) (map[string]RecoveryFile, error)
}
