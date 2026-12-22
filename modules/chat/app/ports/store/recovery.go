package store

import (
	"context"

	"github.com/legrch/farol/modules/chat/domain/handoff"
	"github.com/legrch/farol/modules/chat/domain/journal"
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

// RecoveryArchive preserves an empty Chat and reads the preserved evidence.
type RecoveryArchive interface {
	Preserve(ctx context.Context, in EmptyRecoveryInput, v EmptyRecoveryInspection, rechecks RecoveryRechecks) (*RecoveryPreservation, error)
	Verify(ctx context.Context, profile recovery.RecoveryProfile, computer, task recovery.RecoveryRoot, p *RecoveryPreservation) error
	Pending(in PreparedEmptyInput) (RecoveryFile, error)
	Archived(ctx context.Context, in PreparedEmptyInput) (map[string]RecoveryFile, error)
}
