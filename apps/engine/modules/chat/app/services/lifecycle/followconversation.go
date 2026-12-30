package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// FollowConversationCommand is the next turn after a settled one.
type FollowConversationCommand struct {
	Previous *Conversation
	Input    conversation.Input
}

// FollowConversationResult accompanies an error too: a turn that was admitted
// but not queued stays owned by its caller.
type FollowConversationResult struct{ Conversation *Conversation }

func (s *Service) FollowConversation(ctx context.Context, cmd FollowConversationCommand) (*FollowConversationResult, error) {
	previous, input := cmd.Previous, cmd.Input
	if s == nil || ctx == nil || previous == nil || previous.owner != s || previous.handle == nil {
		return nil, Invalid
	}
	s.deps.Gate.Lock()
	if err := s.available(ctx); err != nil {
		s.deps.Gate.Unlock()
		return nil, err
	}
	h := previous.handle
	view, err := s.queue.Snapshot(identity(h.fixed))
	if err != nil || !followSettled(h, view) {
		s.deps.Gate.Unlock()
		return nil, Unsettled
	}
	old := h.fixed
	b := input.Binding
	if old.ProfileID != b.ProfileID || old.BackendGeneration != b.BackendGeneration || old.OwnerID != b.OwnerID || old.SessionID != b.SessionID || old.TaskID != b.TaskID || old.TaskEpoch != b.TaskEpoch || old.ParticipantID != b.ParticipantID || input.Selection != h.target.Selection || input.Required != h.target.Required || input.Resolution != h.target.Resolution || b.OperationID == old.OperationID || b.TurnID == old.TurnID || b.TurnGeneration <= old.TurnGeneration {
		s.deps.Gate.Unlock()
		return nil, Mismatch
	}
	target := conversation.Target{Mode: conversation.OwnedSaved, Required: input.Required, ConversationID: previous.providerID, Selection: input.Selection, PreviousUserTurnID: h.output.UserID, PreviousReplyID: h.output.ReplyID, Resolution: input.Resolution}
	s.deps.Gate.Unlock()
	// Follow keeps the original disclosure guard for each newly admitted turn.
	c, err := s.createConversationFrom(ctx, input, target, previous, previous.sendAuthorization, previous.retained)
	if c == nil {
		return nil, err
	}
	return &FollowConversationResult{Conversation: c}, err
}

// followable reports whether a new turn may follow c: c is the latest turn of
// its conversation, or the latest one follows c and was never queued, so nothing
// will start it. The owner's gate is held.
func (c *Conversation) followable() bool {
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
	return refused != nil && refused != Busy
}

// followSettled reads prerequisites under the owning gate. Follow keeps its
// exact known successor replay; only a new admission requires a followable
// handle.
func followSettled(h *Handle, view turn.Snapshot) bool {
	return !h.observing && view.HasResult && view.Result.Outcome == turn.Completed && h.output.Complete && view.DeliveryAcknowledged && view.LifecycleSettled && h.releasedRevision != 0 && view.OutstandingCallID == "" && h.unresolvedCallID == ""
}
