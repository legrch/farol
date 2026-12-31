package lifecycle

import (
	"context"

	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// AcknowledgeResult checks the immutable admission. The journal transition
// still requires the retained result of this same handle under the owner gate.
func (c *liveConversation) AcknowledgeResult(ctx context.Context, binding turn.TurnBinding, resultID string) error {
	original, ok := c.Admission()
	if !ok {
		return domainlifecycle.Invalid
	}
	if original != binding {
		return turn.Correlation
	}
	return c.acknowledge(ctx, resultID)
}

func (c *liveConversation) acknowledge(ctx context.Context, resultID string) error {
	if c == nil || c.owner == nil || c.handle == nil {
		return domainlifecycle.Invalid
	}
	s, h := c.owner, c.handle
	s.deps.Gate.Lock()
	member := c.member()
	s.deps.Gate.Unlock()
	if !member {
		return domainlifecycle.Mismatch
	}
	view, err := h.transition(ctx, acknowledge(resultID))
	if err != nil {
		return err
	}
	return h.releaseIfReady(ctx, *view)
}

func (c *liveConversation) AcknowledgeFrame(ctx context.Context, sequence uint64) (stream.AckStatus, error) {
	if c == nil || c.owner == nil || c.handle == nil || ctx == nil {
		return "", domainlifecycle.Invalid
	}
	s, h := c.owner, c.handle
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if !c.member() {
		return "", domainlifecycle.Mismatch
	}
	if err := s.settlementAvailable(ctx); err != nil {
		return "", err
	}
	if h.observing {
		return "", domainlifecycle.Busy
	}
	if h.staged != nil {
		return "", turn.Transition
	}
	return h.frames.Acknowledge(stream.ScopeOf(h.fixed), sequence)
}

func (h *handle) releaseIfReady(ctx context.Context, view turn.Snapshot) error {
	s := h.owner
	// A turn that has no reservation has no slot to release.
	if !view.Reserved || !view.DeliveryAcknowledged || !view.LifecycleSettled || view.Result.Outcome == turn.UnknownOutcome {
		return nil
	}
	s.deps.Gate.Lock()
	released := h.releasedRevision != 0
	s.deps.Gate.Unlock()
	if released {
		return nil
	}
	_, err := h.transition(ctx, release(view.Reservation))
	return err
}
