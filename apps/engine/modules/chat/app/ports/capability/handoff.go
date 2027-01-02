package capability

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

// HandoffRecorder completes a provisional observation only after the host
// confirms the reply. A failed confirmation leaves the publication unknown.
type HandoffRecorder interface {
	ObserveTerminal(ctx context.Context, terminal handoff.Terminal, confirm func(context.Context) error) error
}

// HandoffRecorders opens the handoff owner over an open store as a recorder.
type HandoffRecorders interface {
	Open(repoport.HandoffStore) (HandoffRecorder, error)
}

// HandoffPublisher records the clean retirement of this start: the publication
// of what the retiring owner proves, then the host's ACK of it, which answers
// the durable ACK head digest. Neither is retried after a possible publication.
type HandoffPublisher interface {
	Capture(context.Context, CaptureHandoffParams) (*handoff.Publication, error)
	Acknowledge(ctx context.Context, ack handoff.ACK) ([32]byte, error)
}

type CaptureHandoffParams struct {
	Binding   handoff.Binding
	HandoffID string
	Origin    repoport.CleanRetirement
}

// HandoffHistory is a consumed predecessor as its reader sees it. WithCurrent
// holds the handoff gate while admitted answers, the owner and its known head
// are checked and read runs; a nil read only checks.
type HandoffHistory interface {
	Scope() journal.Scope
	Anchor() repoport.HistoryAnchor
	WithCurrent(ctx context.Context, admitted func() error, read func(repoport.HandoffHistoryStore) error) error
}

type RetirementDrain interface {
	Retire(context.Context) (repoport.CleanRetirement, error)
	Handoff() error
}

type SessionDrain interface {
	Session(context.Context) error
}
