package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

// WithConversation exposes only content-free live state under the owning gate.
// Callbacks cannot perform IO/mutation/reentry or mint admission.
func (c *liveConversation) WithConversation(ctx context.Context, inspect func(conversation.State) error) error {
	return busy(c.withConversation(ctx, inspect))
}

func (c *liveConversation) withConversation(ctx context.Context, inspect func(conversation.State) error) error {
	if c == nil || c.owner == nil || c.handle == nil || ctx == nil || inspect == nil {
		return domain.ErrLifecycleInvalid
	}
	s, h := c.owner, c.handle
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if !c.member() {
		return domain.ErrLifecycleMismatch
	}
	if err := s.settlementAvailable(ctx); err != nil {
		return err
	}
	if h.observing {
		return domain.ErrLifecycleBusy
	}
	view, err := s.queue.Snapshot(h.fixed.Identity())
	if err != nil {
		return err
	}
	if err := inspect(conversation.State{
		Binding:                h.fixed,
		ProviderConversationID: c.providerID,
		Requested:              h.target.Selection,
		Prepared:               view.Bound && h.releasedRevision == 0,
		Phase:                  string(view.Phase),
		Evidence:               h.verification.Evidence(h.target.Selection, h.target.Resolution),
		HasResult:              view.HasResult,
		Unsent:                 view.Unsent(),
		DeliveryAcknowledged:   view.DeliveryAcknowledged,
		LifecycleSettled:       view.LifecycleSettled,
		Released:               h.releasedRevision != 0,
		FollowReady:            !s.frozen && c.root != nil && c.followable() && followSettled(h, view),
	}); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return domain.ErrLifecycleCancelled
	}
	return nil
}
