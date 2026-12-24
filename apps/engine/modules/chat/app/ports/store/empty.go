package store

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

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
