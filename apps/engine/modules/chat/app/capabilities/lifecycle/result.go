package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func (c *liveConversation) Result(ctx context.Context) (*conversation.Result, error) {
	result, err := c.result(ctx)
	return result, busy(err)
}

func (c *liveConversation) result(ctx context.Context) (*conversation.Result, error) {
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
	if h.observing {
		return nil, domainlifecycle.Busy
	}
	view, err := s.queue.Snapshot(h.fixed.Identity())
	if err != nil {
		return nil, err
	}
	if !view.HasResult {
		return nil, domainlifecycle.Unsettled
	}
	return &conversation.Result{Binding: h.fixed, ProviderConversationID: c.providerID, ProviderUserTurnID: h.output.UserID, ProviderReplyID: h.output.ReplyID, ResultID: view.Result.ID, Requested: h.target.Selection, Observed: h.verification.Observed.Projection(), Text: h.output.Text(), Evidence: h.verification.Evidence(h.target.Selection, h.target.Resolution), Phase: string(view.Phase), Outcome: string(view.Result.Outcome), Code: view.Result.Code, Complete: view.Result.Outcome == turn.Completed && h.output.Complete, Acknowledged: view.DeliveryAcknowledged}, nil
}
