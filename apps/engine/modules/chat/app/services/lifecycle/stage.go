package lifecycle

import (
	"context"
	"unicode/utf8"

	hexdigest "github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Stage binds the guard to the original bare admission. Only Confirm can
// queue it after the consumer has finished its own checks.
func (o Owner) Stage(ctx context.Context, h *Handle, input conversation.Input, authorization capability.SendAuthorization) (*Conversation, error) {
	if authorization == nil {
		return nil, domainlifecycle.Invalid
	}
	s := o.Service
	if s == nil || ctx == nil || h == nil || h.owner != s {
		return nil, domainlifecycle.Invalid
	}
	if input.Binding != h.fixed {
		return nil, domainlifecycle.Mismatch
	}
	target := conversation.Target{Mode: conversation.NewSaved, Required: input.Required, Selection: input.Selection, Resolution: input.Resolution}
	if !target.Valid() || len(input.Prompt) == 0 || len(input.Prompt) > promptBytesLimit || !utf8.ValidString(input.Prompt) {
		return nil, domainlifecycle.Invalid
	}
	if s.deps.IntentDigests == nil || s.deps.ResultBytesLimit < OutputBytesLimit {
		return nil, domainlifecycle.Unavailable
	}
	if s.deps.Browser == nil {
		return nil, domainlifecycle.Unavailable
	}
	digest, err := s.intentDigest(input.Binding, target, input.Prompt)
	if err != nil {
		return nil, err
	}
	if !hexdigest.Valid(digest) {
		return nil, domainlifecycle.Invalid
	}
	s.deps.Gate.Lock()
	if s.handles[h.fixed.OperationID] != h {
		s.deps.Gate.Unlock()
		return nil, domainlifecycle.Mismatch
	}
	if err := s.available(ctx); err != nil {
		s.deps.Gate.Unlock()
		return nil, err
	}
	if c := h.conversation; c != nil {
		if !h.readPromoted {
			s.deps.Gate.Unlock()
			return nil, turn.Transition
		}
		if h.digest != digest || h.target != target {
			s.deps.Gate.Unlock()
			return nil, turn.Conflict
		}
		s.deps.Gate.Unlock()
		return c, nil
	}
	if staged := h.staged; staged != nil {
		if staged.digest != digest || staged.conversation.target != target {
			s.deps.Gate.Unlock()
			return nil, turn.Conflict
		}
		s.deps.Gate.Unlock()
		return staged.conversation, nil
	}
	if _, err := s.bare(h); err != nil {
		s.deps.Gate.Unlock()
		return nil, err
	}
	frames, err := stream.New(stream.ScopeOf(h.fixed), stream.DefaultLimits())
	if err != nil {
		s.deps.Gate.Unlock()
		return nil, err
	}
	c := &Conversation{owner: s, input: input, target: target, handle: h, sendAuthorization: authorization}
	c.root = c
	h.staged = &stagedConversation{conversation: c, digest: digest, frames: frames}
	s.deps.Gate.Unlock()
	return c, nil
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
		return domainlifecycle.Invalid
	}
	s, h := c.owner, c.handle
	s.deps.Gate.Lock()
	if s.handles[h.fixed.OperationID] != h {
		s.deps.Gate.Unlock()
		return domainlifecycle.Mismatch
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
	before, err := s.queue.Snapshot(m.handle.fixed.Identity())
	if err != nil {
		s.unknown = true
		return domainlifecycle.Unsettled
	}
	candidate := s.queue.Clone()
	after, err := candidate.Cancel(m.handle.fixed.Identity(), m.handle.fixed.OperationID)
	if err != nil {
		s.unknown = true
		return domainlifecycle.Unsettled
	}
	m.handle.closed = true
	m.candidate = candidate
	m.entry = repo.JournalEntry{Binding: m.handle.fixed, Kind: journal.Cancel, Before: before, After: after, Closed: true}
	return nil
}
