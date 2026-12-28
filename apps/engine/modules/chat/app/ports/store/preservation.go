package store

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

// PreservedRecoveryObservation is a content-free projection supplied by canonical
// inspectors under retained claims. Physical identities and digests are caller
// supplied comparisons, not proof of custody, closure or successful effects.
type PreservedRecoveryObservation struct {
	Scope                                                       journal.Scope
	ParentRoot, ChatRoot, ResultsRoot, ResultsStorageRoot       journal.Root
	HandoffDigest, LifecycleDigest, ResultsDigest               [32]byte
	HandoffSteps, WriteCount, TurnCount, PlanCount, ResultCount int
	Incarnations                                                []string
	RetirementPresent, ResultsUnresolved                        bool
}
