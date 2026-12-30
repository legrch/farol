package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// StageConversationCommand names the bare admission to promote, its input and
// the consumer's check of every Send, which is required.
type StageConversationCommand struct {
	Admission     *Handle
	Input         conversation.Input
	Authorization capability.SendAuthorization
}

// StageConversationResult is the staged conversation, which Confirm queues.
type StageConversationResult struct{ Conversation *Conversation }

// StageConversation is the first of two steps of a promotion whose consumer
// still has checks of its own to pass. It captures the final disclosure check
// with this same turn, which even a direct Handle.Send cannot bypass, and writes
// nothing: the turn stays a bare admission, so no preparation can reserve it.
// Only Conversation.Confirm queues it; until then it takes no other transition.
func (s *Service) StageConversation(ctx context.Context, cmd StageConversationCommand) (*StageConversationResult, error) {
	if cmd.Authorization == nil {
		return nil, Invalid
	}
	c, err := s.promoteConversation(ctx, cmd.Admission, cmd.Input, cmd.Authorization)
	if err != nil {
		return nil, err
	}
	return &StageConversationResult{Conversation: c}, nil
}

// Confirm queues a staged conversation and keeps Chat's writer until live has
// answered, so no preparation can see the turn before then. True publishes the
// promoted handle. False cancels the turn from the same pending candidate with
// the ordinary cancel entry: it was never reservable.
//
// live runs without the Chat gate, so it may take its consumer's locks, which
// come before the gate. It must not call into Chat.
//
// The context bounds only the wait for the writer. Busy precedes any write; once
// a write starts, neither it nor its continuation is cancelled with the caller,
// and live is what sees a gone caller. A lost write of either entry fences the
// owner and is never repeated. Repeating Confirm after known writes does nothing.
func (c *Conversation) Confirm(ctx context.Context, live func() bool) error {
	if c == nil || c.owner == nil || c.handle == nil || ctx == nil || live == nil {
		return Invalid
	}
	s, h := c.owner, c.handle
	s.deps.Gate.Lock()
	if s.handles[h.fixed.OperationID] != h {
		s.deps.Gate.Unlock()
		return Mismatch
	}
	if err := s.available(ctx); err != nil {
		s.deps.Gate.Unlock()
		return err
	}
	if h.conversation == c && h.readPromoted {
		s.deps.Gate.Unlock()
		return nil
	}
	if h.staged == nil || h.staged.conversation != c {
		s.deps.Gate.Unlock()
		return turn.Transition
	}
	m, err := s.queueConversation(h, h.staged)
	s.deps.Gate.Unlock()
	if err != nil {
		return err
	}
	writing := context.WithoutCancel(ctx)
	if err := s.commit(writing, m, false); err != nil {
		return err
	}
	held := live()
	s.deps.Gate.Lock()
	if err := s.current(writing, m); err != nil {
		s.deps.Gate.Unlock()
		return err
	}
	if held {
		m.publishPromotion()
		s.pending = nil
		s.deps.Gate.Unlock()
		return nil
	}
	err = s.stageWithdrawnPromotion(m)
	s.deps.Gate.Unlock()
	if err != nil {
		return err
	}
	return s.commit(writing, m, true)
}

// stageWithdrawnPromotion continues an unpublished promotion, under the Gate that
// found it current, with the same turn's cancel. It reuses the pending writer, as
// the withdrawal ACK does.
func (s *Service) stageWithdrawnPromotion(m *mutation) error {
	before, err := s.queue.Snapshot(identity(m.handle.fixed))
	if err != nil {
		s.unknown = true
		return Unsettled
	}
	candidate := s.queue.Clone()
	after, err := candidate.Cancel(identity(m.handle.fixed), m.handle.fixed.OperationID)
	if err != nil {
		s.unknown = true
		return Unsettled
	}
	m.handle.closed = true
	m.candidate = candidate
	m.entry = repo.JournalEntry{Binding: m.handle.fixed, Kind: "cancel", Before: before, After: after, Closed: true}
	return nil
}
