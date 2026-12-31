package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Follow refuses a conversation that this owner did not admit.
func (s *Capability) Follow(ctx context.Context, previous capability.LiveConversation, input conversation.Input) (capability.LiveConversation, error) {
	live, ok := previous.(*liveConversation)
	if !ok {
		return nil, domainlifecycle.Invalid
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
		return nil, domainlifecycle.Invalid
	}
	s.deps.Gate.Lock()
	if err := s.available(ctx); err != nil {
		s.deps.Gate.Unlock()
		return nil, err
	}
	if !previous.member() {
		s.deps.Gate.Unlock()
		return nil, domainlifecycle.Mismatch
	}
	h := previous.handle
	view, err := s.queue.Snapshot(h.fixed.Identity())
	if err != nil || !followSettled(h, view) {
		s.deps.Gate.Unlock()
		return nil, domainlifecycle.Unsettled
	}
	if !input.Follows(h.fixed, h.target) {
		s.deps.Gate.Unlock()
		return nil, domainlifecycle.Mismatch
	}
	target := input.After(previous.providerID, h.output.UserID, h.output.ReplyID)
	s.deps.Gate.Unlock()
	// Follow keeps the original disclosure guard for each newly admitted turn.
	return s.createConversationFrom(ctx, input, target, previous, previous.sendAuthorization)
}

// followable reports whether a new turn may follow c: c is the latest turn of
// its conversation, or the latest one follows c and was never queued, so nothing
// will start it. The owner's gate is held.
func (c *liveConversation) followable() bool {
	latest := c.root.latest
	if latest == c {
		return true
	}
	if latest == nil || latest.previous != c {
		return false
	}
	// nil once a queueing is published, Busy while the creator is still at it,
	// and otherwise the refusal the creator gave up with.
	refused := latest.handle.unqueued
	return refused != nil && refused != domainlifecycle.Busy
}

// followSettled reads prerequisites under the owning gate. Follow keeps its
// exact known successor replay; only a new admission requires a followable
// handle.
func followSettled(h *handle, view turn.Snapshot) bool {
	return !h.observing && view.Followable() && h.output.Complete && h.releasedRevision != 0
}
