package lifecycle

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// AcknowledgeResult checks the immutable admission. The journal transition
// still requires the retained result of this same handle under the owner gate.
func (c *liveConversation) AcknowledgeResult(ctx context.Context, params capabilityport.AcknowledgeResultParams) error {
	original := c.Admission()
	if original == nil {
		return domain.ErrLifecycleInvalid
	}
	if *original != params.Binding {
		return domain.ErrTurnCorrelation
	}
	return c.acknowledge(ctx, params.ResultID)
}

func (c *liveConversation) acknowledge(ctx context.Context, resultID string) error {
	if c == nil || c.owner == nil || c.handle == nil {
		return domain.ErrLifecycleInvalid
	}
	s, h := c.owner, c.handle
	s.deps.Gate.Lock()
	member := c.member()
	s.deps.Gate.Unlock()
	if !member {
		return domain.ErrLifecycleMismatch
	}
	view, err := h.transition(ctx, acknowledge(resultID))
	if err != nil {
		return err
	}
	return h.releaseIfReady(ctx, *view)
}

func (c *liveConversation) AcknowledgeFrame(ctx context.Context, sequence uint64) (stream.AckStatus, error) {
	if c == nil || c.owner == nil || c.handle == nil || ctx == nil {
		return "", domain.ErrLifecycleInvalid
	}
	s, h := c.owner, c.handle
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if !c.member() {
		return "", domain.ErrLifecycleMismatch
	}
	if err := s.settlementAvailable(ctx); err != nil {
		return "", err
	}
	if h.observing {
		return "", domain.ErrLifecycleBusy
	}
	if h.staged != nil {
		return "", domain.ErrTurnTransition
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
