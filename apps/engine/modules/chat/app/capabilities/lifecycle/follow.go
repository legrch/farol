package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

// Follow refuses a conversation that this owner did not admit.
func (s *Capability) Follow(ctx context.Context, previous capabilityport.LiveConversation, input conversation.Input) (capabilityport.LiveConversation, error) {
	live, ok := previous.(*liveConversation)
	if !ok {
		return nil, domain.ErrLifecycleInvalid
	}
	followed, err := s.follow(ctx, live, input)
	if followed == nil {
		return nil, err
	}
	return followed, err
}

// follow admits a new turn after this owner's exact, settled predecessor.
func (s *Capability) follow(ctx context.Context, previous *liveConversation, input conversation.Input) (*liveConversation, error) {
	if s == nil || ctx == nil || previous == nil || previous.owner != s || previous.handle == nil {
		return nil, domain.ErrLifecycleInvalid
	}
	s.deps.Gate.Lock()
	if err := s.available(ctx); err != nil {
		s.deps.Gate.Unlock()
		return nil, err
	}
	if !previous.member() {
		s.deps.Gate.Unlock()
		return nil, domain.ErrLifecycleMismatch
	}
	h := previous.handle
	view, err := s.queue.Snapshot(h.fixed.Identity())
	if err != nil || !followSettled(h, view) {
		s.deps.Gate.Unlock()
		return nil, domain.ErrLifecycleUnsettled
	}
	if !input.Follows(h.fixed, h.target) {
		s.deps.Gate.Unlock()
		return nil, domain.ErrLifecycleMismatch
	}
	target := input.After(previous.providerID, h.output.UserID(), h.output.ReplyID())
	s.deps.Gate.Unlock()
	// Follow keeps the original disclosure guard for each newly admitted turn.
	return s.createConversationFrom(ctx, input, target, previous, previous.sendAuthorization)
}
