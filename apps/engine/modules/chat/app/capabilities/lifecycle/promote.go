package lifecycle

import (
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/output"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// bare reads an admission that nothing has moved yet. The caller holds Gate.
func (s *Capability) bare(h *handle) (turn.Snapshot, error) {
	view, err := s.queue.Snapshot(h.fixed.Identity())
	if err != nil || h.closed || h.observing || !view.Bare() {
		return turn.Snapshot{}, turn.Transition
	}
	return view, nil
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
	m := s.begin(candidate, h, repo.JournalEntry{Binding: h.fixed, Kind: journal.PromoteConversation, Before: before, After: after, IntentDigest: staged.digest})
	m.promotion = staged
	return m, nil
}

// publishPromotion runs only under the commit gate after its exact known receipt.
func (m *mutation) publishPromotion() {
	p, h := m.promotion, m.handle
	c := p.conversation
	h.conversation, h.target, h.digest = c, c.target, p.digest
	h.staged = nil
	h.prompt, c.input.Prompt = c.input.Prompt, ""
	h.frames, h.output = p.frames, output.New(OutputBytesLimit, c.target.PreviousUserTurnID, c.target.PreviousReplyID)
	h.readPromoted = true
	h.sendAuthorization = c.sendAuthorization
	c.root.latest = c
}
