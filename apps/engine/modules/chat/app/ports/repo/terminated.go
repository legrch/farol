package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// TerminatedHandoffObservation is the held terminated-retirement handoff
// claim's canonical observation; Steps counts its recorded stages.
type TerminatedHandoffObservation struct {
	Scope                journal.Scope
	ParentRoot, ChatRoot journal.Root
	HeadDigest           [32]byte
	HeadStage            handoff.Stage
	Publication          handoff.Publication
	NextBinding          handoff.Binding
	AttemptID            string
	Steps                int
	Head                 *handoff.Head
}

// TerminatedHandoffClaim holds the original handoff journal of a terminated
// retirement.
type TerminatedHandoffClaim interface {
	Observation() (TerminatedHandoffObservation, error)
	Verify() error
	Close() error
}

// TerminatedHandoffs acquires the terminated-retirement handoff claim.
type TerminatedHandoffs interface {
	Handoff(ctx context.Context, profile recovery.RecoveryProfile, chat recovery.RecoveryRoot, scope journal.Scope) (TerminatedHandoffClaim, error)
}
