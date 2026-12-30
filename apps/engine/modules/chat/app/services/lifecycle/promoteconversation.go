package lifecycle

import (
	"context"
	"unicode/utf8"

	hexdigest "github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/output"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// PromoteConversationCommand names the bare admission to promote and its input.
type PromoteConversationCommand struct {
	Admission *Handle
	Input     conversation.Input
}

// PromoteConversationResult is the queued conversation.
type PromoteConversationResult struct{ Conversation *Conversation }

// PromoteConversation binds conversation intent to the actual bare admission.
// The original queue admission digest remains admission-only deduplication;
// the promoted handle's digest is the full canonical intent used by Send.
// No browser operation occurs here, and no replacement turn/handle is minted.
func (s *Service) PromoteConversation(ctx context.Context, cmd PromoteConversationCommand) (*PromoteConversationResult, error) {
	c, err := s.promoteConversation(ctx, cmd.Admission, cmd.Input, nil)
	if err != nil {
		return nil, err
	}
	return &PromoteConversationResult{Conversation: c}, nil
}

func (s *Service) promoteConversation(ctx context.Context, h *Handle, input conversation.Input, authorization capability.SendAuthorization) (*Conversation, error) {
	if s == nil || ctx == nil || h == nil || h.owner != s {
		return nil, Invalid
	}
	if input.Binding != h.fixed {
		return nil, Mismatch
	}
	target := conversation.Target{Mode: conversation.NewSaved, Required: input.Required, Selection: input.Selection, Resolution: input.Resolution}
	if !target.Valid() || len(input.Prompt) == 0 || len(input.Prompt) > PromptBytesLimit || !utf8.ValidString(input.Prompt) {
		return nil, Invalid
	}
	if s.deps.IntentDigests == nil || s.deps.ResultBytesLimit < OutputBytesLimit {
		return nil, Unavailable
	}
	if s.deps.Browser == nil {
		return nil, Unavailable
	}
	digest, err := s.intentDigest(input.Binding, target, input.Prompt)
	if err != nil {
		return nil, err
	}
	if !hexdigest.Valid(digest) {
		return nil, Invalid
	}
	s.deps.Gate.Lock()
	if s.handles[h.fixed.OperationID] != h {
		s.deps.Gate.Unlock()
		return nil, Mismatch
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
		if h.digest != digest || h.target != target || (h.sendAuthorization == nil) != (authorization == nil) {
			s.deps.Gate.Unlock()
			return nil, turn.Conflict
		}
		s.deps.Gate.Unlock()
		return c, nil
	}
	if staged := h.staged; staged != nil {
		// Only a stage with an authorization is ever left unconfirmed.
		if staged.digest != digest || staged.conversation.target != target || authorization == nil {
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
	frames, err := stream.New(streamScope(h.fixed), stream.DefaultLimits())
	if err != nil {
		s.deps.Gate.Unlock()
		return nil, err
	}
	c := &Conversation{owner: s, input: input, target: target, handle: h, sendAuthorization: authorization}
	c.root = c
	staged := &stagedConversation{conversation: c, digest: digest, frames: frames}
	if authorization != nil {
		h.staged = staged
		s.deps.Gate.Unlock()
		return c, nil
	}
	// Without a consumer check both steps share this one hold of the gate.
	m, err := s.queueConversation(h, staged)
	s.deps.Gate.Unlock()
	if err != nil {
		return nil, err
	}
	if err := s.commit(ctx, m, true); err != nil {
		return nil, err
	}
	return c, nil
}

// bare reads an admission that nothing has moved yet. The caller holds Gate.
func (s *Service) bare(h *Handle) (turn.Snapshot, error) {
	view, err := s.queue.Snapshot(identity(h.fixed))
	if err != nil || h.closed || h.observing || h.unresolvedCallID != "" || !bareReadAdmission(view) {
		return turn.Snapshot{}, turn.Transition
	}
	return view, nil
}

// queueConversation stages the promotion write. The caller holds Gate.
func (s *Service) queueConversation(h *Handle, staged *stagedConversation) (*mutation, error) {
	before, err := s.bare(h)
	if err != nil {
		return nil, err
	}
	candidate := s.queue.Clone()
	after, err := candidate.Enqueue(identity(h.fixed))
	if err != nil {
		return nil, err
	}
	m := s.begin(candidate, h, repo.JournalEntry{Binding: h.fixed, Kind: "promote-conversation", Before: before, After: after, IntentDigest: staged.digest})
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
