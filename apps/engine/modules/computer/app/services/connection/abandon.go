package connection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// AbandonCommand says that the pipe to the desktop ended.
type AbandonCommand struct{}

// AbandonResult is its answer.
type AbandonResult struct{}

// Abandon is the desktop gone, with or without a Quit of its own: no start sends
// anything more, and a client that is not ready is waited for no longer. A write
// of the client's profile that is under way is still waited for. It waits for
// nothing itself.
func (s *Service) Abandon(ctx context.Context, _ AbandonCommand) (*AbandonResult, error) {
	s.deps.Starts.Signal(ctx, capability.ConnectionAbandoned)
	return &AbandonResult{}, nil
}
