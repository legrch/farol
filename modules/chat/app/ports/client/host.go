package client

import (
	"context"

	"github.com/legrch/farol/modules/chat/domain/turn"
)

// Host is the side of Route B that serves the Codex host, for what the owner of
// the turns decides without being asked. It must not call back into that owner
// before it returns.
type Host interface {
	// Ended: a turn's lifetime passed or the owner closed. The open response,
	// if the host still listens, fails with the code, and the pending call, if
	// there is one, is rejected.
	Ended(turn.Ending)
	// Acknowledge: the context delivered with the turn reached its
	// conversation.
	Acknowledge(ctx context.Context, id turn.ID)
}
