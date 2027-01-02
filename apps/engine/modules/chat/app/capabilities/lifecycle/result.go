package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func (c *liveConversation) Result(ctx context.Context) (*conversation.Result, error) {
	result, err := c.result(ctx)
	return result, busy(err)
}

func (c *liveConversation) result(ctx context.Context) (*conversation.Result, error) {
	if c == nil || c.owner == nil || c.handle == nil || ctx == nil {
		return nil, domain.ErrLifecycleInvalid
	}
	s, h := c.owner, c.handle
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if !c.member() {
		return nil, domain.ErrLifecycleMismatch
	}
	if err := s.settlementAvailable(ctx); err != nil {
		return nil, err
	}
	if h.observing {
		return nil, domain.ErrLifecycleBusy
	}
	view, err := s.queue.Snapshot(h.fixed.Identity())
	if err != nil {
		return nil, err
	}
	if !view.HasResult {
		return nil, domain.ErrLifecycleUnsettled
	}
	return &conversation.Result{
		Binding:                h.fixed,
		ProviderConversationID: c.providerID,
		ProviderUserTurnID:     h.output.UserID(),
		ProviderReplyID:        h.output.ReplyID(),
		ResultID:               view.Result.ID,
		Requested:              h.target.Selection,
		Observed:               h.verification.Observed.Projection(),
		Text:                   h.output.Text(),
		Evidence:               h.verification.Evidence(h.target.Selection, h.target.Resolution),
		Phase:                  string(view.Phase),
		Outcome:                string(view.Result.Outcome),
		Code:                   view.Result.Code,
		Complete:               view.Result.Outcome == turn.Completed && h.output.Complete(),
		Acknowledged:           view.DeliveryAcknowledged,
	}, nil
}
