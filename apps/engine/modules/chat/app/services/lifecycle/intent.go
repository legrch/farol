package lifecycle

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/output"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// PromoteConversationCommand names the bare admission to promote and its input.
type PromoteConversationCommand struct {
	Admission *Handle
	Input     capability.ConversationInput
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

// StageConversationCommand names the bare admission to promote, its input and
// the consumer's check of every Send, which is required.
type StageConversationCommand struct {
	Admission     *Handle
	Input         capability.ConversationInput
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

func (s *Service) promoteConversation(ctx context.Context, h *Handle, input capability.ConversationInput, authorization capability.SendAuthorization) (*Conversation, error) {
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
	if _, ok := s.deps.Browser.(client.VerifiedBrowser); !ok {
		return nil, Unavailable
	}
	digest, err := s.intentDigest(input.Binding, target, input.Prompt)
	if err != nil {
		return nil, err
	}
	if !validIntentDigest(digest) {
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

// WithdrawReadIntentCommand names the bare admission to withdraw.
type WithdrawReadIntentCommand struct{ Admission *Handle }

type WithdrawReadIntentResult struct{}

// WithdrawReadIntent closes only the actual bare, never-dispatched admission.
// Known cancellation and the explicit business ACK use the same owning journal.
// A successful exact duplicate only observes terminal state. Pending/unknown
// writes cannot authorize a cancellation or acknowledgement retry.
func (s *Service) WithdrawReadIntent(ctx context.Context, cmd WithdrawReadIntentCommand) (*WithdrawReadIntentResult, error) {
	if err := s.withdrawReadIntent(ctx, cmd.Admission); err != nil {
		return nil, err
	}
	return &WithdrawReadIntentResult{}, nil
}

func (s *Service) withdrawReadIntent(ctx context.Context, h *Handle) error {
	if s == nil || ctx == nil || h == nil || h.owner != s {
		return Invalid
	}
	s.deps.Gate.Lock()
	if s.handles[h.fixed.OperationID] != h {
		s.deps.Gate.Unlock()
		return Mismatch
	}
	if err := s.settlementAvailable(ctx); err != nil {
		s.deps.Gate.Unlock()
		return err
	}
	before, err := s.queue.Snapshot(identity(h.fixed))
	if err != nil || h.conversation != nil || h.staged != nil || h.observing || h.unresolvedCallID != "" {
		s.deps.Gate.Unlock()
		return turn.Transition
	}
	if h.readWithdrawal {
		known := h.closed && before.Phase == turn.Cancelled && before.HasResult && before.Result == (turn.Result{ID: h.fixed.OperationID, Outcome: turn.CancelledOutcome, Code: "NOT_DISPATCHED"}) && before.DeliveryAcknowledged && before.LifecycleSettled && !before.Reserved && h.ackRevision != 0
		s.deps.Gate.Unlock()
		if known {
			return nil
		}
		return Unsettled
	}
	if h.closed || !bareReadAdmission(before) {
		s.deps.Gate.Unlock()
		return turn.Transition
	}
	candidate := s.queue.Clone()
	after, err := candidate.Cancel(identity(h.fixed), h.fixed.OperationID)
	if err != nil {
		s.deps.Gate.Unlock()
		return err
	}
	h.closed, h.readWithdrawal = true, true
	m := s.begin(candidate, h, repo.JournalEntry{Binding: h.fixed, Kind: "cancel", Before: before, After: after, Closed: true})
	m.readWithdrawal = true
	s.deps.Gate.Unlock()
	if err := s.commit(ctx, m, true); err != nil {
		return err
	}
	// The known cancel commit stages this same writer's ACK before releasing
	// Gate. Keep journal IO outside Gate without allowing another writer between.
	return s.commit(ctx, m, true)
}

// stageReadWithdrawalACK runs under the known cancel publication's Gate. Reuse
// the exact pending mutation/fence, as with browser effect settlement; unknown
// cancellation never reaches this continuation and unknown ACK never retries.
func (s *Service) stageReadWithdrawalACK(m *mutation) error {
	candidate := s.queue.Clone()
	after, err := candidate.Acknowledge(identity(m.handle.fixed), m.entry.After.Result.ID)
	if err != nil {
		s.unknown = true
		return Unsettled
	}
	m.candidate = candidate
	m.entry = repo.JournalEntry{Binding: m.handle.fixed, Kind: "acknowledge", Before: m.entry.After, After: after, Closed: true}
	return nil
}

func bareReadAdmission(view turn.Snapshot) bool {
	return view.Phase == turn.Admitted && !view.Reserved && !view.Bound && !view.SendIntent && !view.HasResult && view.OutstandingCallID == ""
}

func validIntentDigest(digest string) bool {
	return len(digest) == 64 && strings.IndexFunc(digest, func(c rune) bool { return !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) }) == -1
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
