package lifecycle

import (
	"context"

	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Events and FrameAcknowledgement use the owning handle's exact scope; socket
// success/disconnect and result reads do not acknowledge business delivery.
func (c *liveConversation) Events(ctx context.Context, after uint64) ([]stream.Frame, error) {
	frames, err := c.events(ctx, after)
	return frames, busy(err)
}

func (c *liveConversation) events(ctx context.Context, after uint64) ([]stream.Frame, error) {
	if c == nil || c.owner == nil || c.handle == nil || ctx == nil {
		return nil, domainlifecycle.Invalid
	}
	s, h := c.owner, c.handle
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if !c.member() {
		return nil, domainlifecycle.Mismatch
	}
	if err := s.settlementAvailable(ctx); err != nil {
		return nil, err
	}
	// A staged conversation has no delivery buffer yet.
	if h.staged != nil {
		return nil, turn.Transition
	}
	return h.frames.After(stream.ScopeOf(h.fixed), after)
}
