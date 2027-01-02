package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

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
func (c *liveConversation) Confirm(ctx context.Context, live func() bool) error {
	if c == nil || c.owner == nil || c.handle == nil || ctx == nil || live == nil {
		return domain.ErrLifecycleInvalid
	}
	s, h := c.owner, c.handle
	s.deps.Gate.Lock()
	if s.handles[h.fixed.OperationID] != h {
		s.deps.Gate.Unlock()
		return domain.ErrLifecycleMismatch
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
		return domain.ErrTurnTransition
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

// queueConversation stages the promotion write. The caller holds Gate.
func (s *Capability) queueConversation(h *handle, staged *stagedConversation) (*mutation, error) {
	before, err := s.bare(h)
	if err != nil {
		return nil, err
	}
	candidate := s.queue.Clone()
	after, err := candidate.Enqueue(h.fixed.Identity())
	if err != nil {
		return nil, err
	}
	m := s.begin(candidate, h, repoport.JournalEntry{
		Binding:      h.fixed,
		Kind:         journal.PromoteConversation,
		Before:       before,
		After:        after,
		IntentDigest: staged.digest,
	})
	m.promotion = staged
	return m, nil
}

// stageWithdrawnPromotion continues an unpublished promotion, under the Gate that
// found it current, with the same turn's cancel. It reuses the pending writer, as
// the withdrawal ACK does.
func (s *Capability) stageWithdrawnPromotion(m *mutation) error {
	before, err := s.queue.Snapshot(m.handle.fixed.Identity())
	if err != nil {
		s.unknown = true
		return domain.ErrLifecycleUnsettled
	}
	candidate := s.queue.Clone()
	after, err := candidate.Cancel(m.handle.fixed.Identity(), m.handle.fixed.OperationID)
	if err != nil {
		s.unknown = true
		return domain.ErrLifecycleUnsettled
	}
	m.handle.closed = true
	m.candidate = candidate
	m.entry = repoport.JournalEntry{
		Binding: m.handle.fixed,
		Kind:    journal.Cancel,
		Before:  before,
		After:   after,
		Closed:  true,
	}
	return nil
}
