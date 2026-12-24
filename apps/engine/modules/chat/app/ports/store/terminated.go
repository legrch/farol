package store

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// TerminatedProfileInput is the trusted selection of one normally terminated,
// empty Chat profile for inspect-terminated-profile. Trusted composition
// selects the original publication and ACK and the complete exact-two mutation
// set independently; persisted records cannot discover or enlarge it. The
// command supplies Profile from its flags; the JSON carries it zero. Field
// names, order and types are the command's input bytes. No field conveys host
// closure or restore authority.
type TerminatedProfileInput struct {
	Profile             recovery.RecoveryProfile
	Publication         handoff.Publication
	KnownACKDigest      [32]byte
	OwnerID, ComputerID string
	AccessDigest        [32]byte
	Mutations           []recovery.ComputerSettledRecord
}

// TerminatedProfileInspection is metadata only, valid while the inspection's
// claims are held. Neither a retirement receipt, an origin proof, a successor
// nor a process-drain assertion is exposed.
type TerminatedProfileInspection struct {
	Scope                journal.Scope
	Computer, Chat, Task recovery.RecoveryRoot
	Access               recovery.ComputerAccessInspection
	Retained             recovery.ComputerSettledInspection
	HandoffDigest        [32]byte
	HandoffSteps         int
	LifecycleDigest      [32]byte
	ResultClaimDigest    [32]byte
}
