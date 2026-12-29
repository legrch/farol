package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

// RecoveryHandoff captures and acknowledges one handoff publication.
type RecoveryHandoff interface {
	Capture(ctx context.Context, b handoff.Binding, id string, origin repo.CleanRetirement) (*handoff.Publication, error)
	Acknowledge(ctx context.Context, a handoff.ACK) ([32]byte, error)
}

// RecoveryHandoffs opens the handoff owner over a store.
type RecoveryHandoffs interface {
	Open(repo.HandoffStore) (RecoveryHandoff, error)
}

// HandoffRecorder completes a provisional observation only after the host
// confirms the reply. A failed confirmation leaves the publication unknown.
type HandoffRecorder interface {
	ObserveTerminal(ctx context.Context, t handoff.Terminal, confirm func(context.Context) error) error
}

// HandoffRecorders opens the handoff owner over an open store as a recorder.
type HandoffRecorders interface {
	Open(repo.HandoffStore) (HandoffRecorder, error)
}
