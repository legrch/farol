package recovery

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

// What a recovery or inspection command observes while its claims are held.
// None of these values conveys recovery, retirement or process authority.

// LifecycleInspection is one read-only lifecycle snapshot.
type LifecycleInspection struct {
	Scope                 journal.Scope
	Root                  journal.Root
	SnapshotDigest        [32]byte
	Version               int
	WriteCount, TurnCount int
	PlanCount             int
	Incarnations          []string
	Retirement            *LifecycleRetirement
}

// LifecycleRetirement is a snapshot's recorded retirement.
type LifecycleRetirement struct {
	PreviousRevision, Revision uint64
	TurnCount                  int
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
	EmptyHead *handoff.Head
}

// PreservedLifecycleObservation is the held lifecycle preservation claim's
// observation. Its counts cover the current snapshot scope only.
type PreservedLifecycleObservation struct {
	Scope                            journal.Scope
	Root                             journal.Root
	SnapshotDigest                   [32]byte
	WriteCount, TurnCount, PlanCount int
	Incarnations                     []string
	Retirement                       *LifecycleRetirement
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

// TerminalObservation is the host's trusted terminal facts of one original
// child, as record-native-terminal received them: digests and the exit code
// keep their wire spellings, which the recording judges.
type TerminalObservation struct {
	HandoffID, ReceiptDigest, AckDigest string
	BackendGeneration                   string
	HostLifetimeID, ChildLaunchID       string
	ExitCode, Signal                    string
	Forced                              bool
}

// Acknowledgement formats a canonical acknowledgement head: the values of the
// desktop wire's retirement acknowledgement.
type Acknowledgement struct {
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
	Acknowledgement Acknowledgement
	LifecycleSHA    string
	ArchiveDigest   string
	NewChatRoot     journal.Root
}

// TerminatedProfileInspection is metadata only, valid while the inspection's
// claims are held. Neither a retirement receipt, an origin proof, a successor
// nor a process-drain assertion is exposed.
type TerminatedProfileInspection struct {
	Scope                journal.Scope
	Computer, Chat, Task RecoveryRoot
	Access               ComputerAccessInspection
	Retained             ComputerSettledInspection
	HandoffDigest        [32]byte
	HandoffSteps         int
	LifecycleDigest      [32]byte
	ResultClaimDigest    [32]byte
}
