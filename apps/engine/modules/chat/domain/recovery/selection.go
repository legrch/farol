package recovery

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

// The owner selections of the recovery and inspection commands, with the plans
// and observations made of them. Field names, order and types of a selection
// are bytes of stdin and of the pending intent; keep them exact.

// EmptyRecoverySelection is an exact maintenance selection. It is neither a
// restored owner nor proof that any previous child or provider stopped.
type EmptyRecoverySelection struct {
	OperationID                            string
	Current                                handoff.Binding
	HeadDigest, LifecycleDigest            [32]byte
	Next                                   journal.Scope
	BuildID, HostLifetimeID, ChildLaunchID string
}

// EmptyRecoveryPlan only selects preservation of an empty closed Chat storage
// incarnation. It deliberately implements no CleanRetirement method. The old
// root, claims and complete journal must remain preserved; a new root must have
// a different physical identity and its own actual live-owner retirement.
type EmptyRecoveryPlan struct {
	Selection   EmptyRecoverySelection
	ArchiveName string
}

// EmptyRecoveryInput is the exact owner selection of one empty-profile
// recovery. The command supplies Profile from its flags; the decoded selection
// carries it zero.
type EmptyRecoveryInput struct {
	Profile             RecoveryProfile
	Selection           EmptyRecoverySelection
	OwnerID, ComputerID string
	AccessDigest        [32]byte
	Mutations           []ComputerSettledRecord
	Interrupted         *InterruptedRecovery
	UnacknowledgedDev   bool
	InstalledEmpty      bool
	InstalledPreserved  bool
	Preserved           []ComputerPreservedRecord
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

// PreservedRecoveryBinding is value metadata for the original Chat namespace.
// Its original host and child lifetimes may be unobserved.
type PreservedRecoveryBinding struct {
	Scope                journal.Scope
	ParentRoot, ChatRoot journal.Root
}

// PreservedRecoverySelection pins independently selected original metadata.
// BuildID, HostLifetimeID and ChildLaunchID identify only future initiating
// maintenance; none attests the original process or grants successor authority.
type PreservedRecoverySelection struct {
	OperationID                                   string
	Current                                       PreservedRecoveryBinding
	Next                                          journal.Scope
	BuildID, HostLifetimeID, ChildLaunchID        string
	HandoffDigest, LifecycleDigest, ResultsDigest [32]byte
}

// PreservedRecoveryPlan selects archive metadata for original Chat. Nonempty
// observations use archive policy; consumed empty history uses empty-recovery
// policy. Neither route changes the enclosing process/maintenance prerequisites.
// It carries no retirement, ACK, terminal, restored handle or admission authority.
// RetainsUnresolvedResults records only the observed unresolved-results status.
type PreservedRecoveryPlan struct {
	Selection                PreservedRecoverySelection
	ArchiveName              string
	RetainsUnresolvedResults bool
}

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

// TerminatedProfileInput is the trusted selection of one normally terminated,
// empty Chat profile for inspect-terminated-profile. Trusted composition
// selects the original publication and ACK and the complete exact-two mutation
// set independently; persisted records cannot discover or enlarge it. The
// command supplies Profile from its flags; the JSON carries it zero. Field
// names, order and types are the command's input bytes. No field conveys host
// closure or restore authority.
type TerminatedProfileInput struct {
	Profile             RecoveryProfile
	Publication         handoff.Publication
	KnownACKDigest      [32]byte
	OwnerID, ComputerID string
	AccessDigest        [32]byte
	Mutations           []ComputerSettledRecord
}
