package lifecycle

import (
	"context"
	"errors"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// The first text serving subset has explicit bounds, with no invented usage or
// tools. A connector selection proves binding only, not a tool execution round.
const PromptBytesLimit = 8192
const OutputBytesLimit = 8192

// Conversation is minted from actual admission, never from a provider URL/ID.
// Each handle captures one logical turn; Follow returns the next owned handle.
// Earlier handles continue to read their own retained result and stream.
type Conversation struct {
	owner                  *Service
	input                  capability.ConversationInput
	target                 conversation.Target
	providerID             string
	handle                 *Handle
	root, previous, latest *Conversation
	sendAuthorization      capability.SendAuthorization
	retained               *retainedContinuation
}

var _ capability.ConversationOwner = (*Conversation)(nil)

type observationKey struct{}

// CreateConversationCommand is the first turn of a new saved conversation.
type CreateConversationCommand struct{ Input capability.ConversationInput }

// CreateConversationResult accompanies an error too: a turn that was admitted
// but not queued stays owned by its caller.
type CreateConversationResult struct{ Conversation *Conversation }

func (s *Service) CreateConversation(ctx context.Context, cmd CreateConversationCommand) (*CreateConversationResult, error) {
	input := cmd.Input
	c, err := s.createConversation(ctx, input, conversation.Target{Mode: conversation.NewSaved, Required: input.Required, Selection: input.Selection, Resolution: input.Resolution}, nil, nil)
	if c == nil {
		return nil, err
	}
	return &CreateConversationResult{Conversation: c}, err
}

// FollowConversationCommand is the next turn after a settled one.
type FollowConversationCommand struct {
	Previous *Conversation
	Input    capability.ConversationInput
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

func (s *Service) createConversation(ctx context.Context, input capability.ConversationInput, target conversation.Target, previous *Conversation, authorization capability.SendAuthorization) (*Conversation, error) {
	return s.createConversationFrom(ctx, input, target, previous, authorization, nil)
}

func (s *Service) createConversationFrom(ctx context.Context, input capability.ConversationInput, target conversation.Target, previous *Conversation, authorization capability.SendAuthorization, retained *retainedContinuation) (*Conversation, error) {
	if s == nil || ctx == nil || !target.Valid() || input.Selection != target.Selection || len(input.Prompt) == 0 || len(input.Prompt) > PromptBytesLimit || !utf8.ValidString(input.Prompt) {
		return nil, Invalid
	}
	if s.deps.IntentDigests == nil || s.deps.ResultBytesLimit < OutputBytesLimit {
		return nil, Unavailable
	}
	if _, ok := s.deps.Browser.(client.VerifiedBrowser); !ok {
		return nil, Unavailable
	}
	if err := retained.current(ctx); err != nil {
		return nil, err
	}
	digest, err := s.conversationDigest(input.Binding, target, input.Prompt, retained)
	if err != nil {
		return nil, err
	}
	s.deps.Gate.Lock()
	if err := s.available(ctx); err != nil {
		s.deps.Gate.Unlock()
		return nil, err
	}
	if h := s.handles[input.Binding.OperationID]; h != nil {
		defer s.deps.Gate.Unlock()
		if !h.replays(input.Binding, digest, &Conversation{target: target, sendAuthorization: authorization, retained: retained}) {
			return nil, turn.Conflict
		}
		// Exact known replay keeps the original guard and performs no new Send.
		// Nothing here queues the turn, so an unqueued one is never a success.
		return h.conversation, h.unqueued
	}
	s.deps.Gate.Unlock()
	c := &Conversation{owner: s, input: input, target: target, previous: previous, sendAuthorization: authorization, retained: retained}
	if previous == nil {
		c.root = c
	} else {
		c.root = previous.root
	}
	h, err := s.admit(ctx, input.Binding, digest, c)
	if err != nil {
		return nil, err
	}
	if h.conversation != c {
		// An exact twin admitted this turn after the lookup above. It queues it.
		s.deps.Gate.Lock()
		defer s.deps.Gate.Unlock()
		return h.conversation, h.unqueued
	}
	if err := retained.current(ctx); err != nil {
		return c, s.keepUnqueued(h, err)
	}
	_, err = s.transition(ctx, h, Change{Action: Enqueue})
	if err != nil {
		return c, s.keepUnqueued(h, err)
	}
	return c, nil
}

// replays reports whether an admission asks for exactly this handle's turn. The
// owner's gate is held.
func (h *Handle) replays(binding turn.TurnBinding, digest string, c *Conversation) bool {
	return h.fixed == binding && h.digest == digest && h.conversation != nil && h.target == c.target &&
		sameRetained(h.conversation.retained, c.retained) && (h.sendAuthorization == nil) == (c.sendAuthorization == nil)
}

// keepUnqueued records the answer an exact replay repeats and returns it. A
// queueing already published by another writer stays. The creator gives up
// here, so another write that held the owner is not reported as Busy: that
// would promise a queueing that nobody is doing.
func (s *Service) keepUnqueued(h *Handle, err error) error {
	if errors.Is(err, Busy) {
		err = Unavailable
	}
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if h.unqueued != nil {
		h.unqueued = err
	}
	return err
}
func (s *Service) intentDigest(binding turn.TurnBinding, target conversation.Target, prompt string) (string, error) {
	if s.deps.IntentDigests == nil || s.deps.Codec == nil {
		return "", Unavailable
	}
	bytes, err := s.deps.Codec.TurnIntent(binding, target, prompt)
	if err != nil {
		return "", Invalid
	}
	digest, err := s.deps.IntentDigests.Digest(bytes)
	if err != nil {
		return "", Invalid
	}
	return digest, nil
}
func (c *Conversation) Send(ctx context.Context, deadline uint64) error {
	if c == nil || c.owner == nil || c.handle == nil || ctx == nil {
		return Invalid
	}
	s, h := c.owner, c.handle
	s.deps.Gate.Lock()
	if err := s.available(ctx); err != nil {
		s.deps.Gate.Unlock()
		return err
	}
	if h.observing {
		s.deps.Gate.Unlock()
		return Busy
	}
	prompt := h.prompt
	if prompt == "" {
		s.deps.Gate.Unlock()
		return turn.Transition
	}
	h.observing = true
	s.deps.Gate.Unlock()
	defer func() { s.deps.Gate.Lock(); h.observing = false; s.deps.Gate.Unlock() }()
	sent, err := s.Send(context.WithValue(ctx, observationKey{}, h), SendCommand{Admission: h, Prompt: prompt, DeadlineMillis: deadline, FailureResultID: h.fixed.OperationID})
	if err != nil {
		return err
	}
	view := sent.Turn
	if view.HasResult {
		s.deps.Gate.Lock()
		defer s.deps.Gate.Unlock()
		frames := h.frames.Clone()
		if err := failureFrames(h, view.Result.Code, frames); err != nil {
			s.unknown = true
			return Unsettled
		}
		h.frames = frames
	}
	return nil
}
func (c *Conversation) Cancel(ctx context.Context) error {
	if c == nil || c.owner == nil || c.handle == nil {
		return Invalid
	}
	_, err := c.owner.Cancel(ctx, CancelCommand{Admission: c.handle, ResultID: c.handle.fixed.OperationID})
	return err
}

// WithConversation exposes only content-free live state under the owning gate.
// Callbacks cannot perform IO/mutation/reentry or mint admission.
func (c *Conversation) WithConversation(ctx context.Context, inspect func(capability.ConversationState) error) error {
	if c == nil || c.owner == nil || c.handle == nil || ctx == nil || inspect == nil {
		return Invalid
	}
	s, h := c.owner, c.handle
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if err := s.settlementAvailable(ctx); err != nil {
		return err
	}
	if h.observing {
		return Busy
	}
	view, err := s.queue.Snapshot(identity(h.fixed))
	if err != nil {
		return err
	}
	if err := inspect(capability.ConversationState{
		Binding: h.fixed, ProviderConversationID: c.providerID, Requested: h.target.Selection,
		Prepared: view.Bound && h.releasedRevision == 0, Phase: string(view.Phase), Evidence: selectionEvidence(h),
		HasResult:            view.HasResult,
		DeliveryAcknowledged: view.DeliveryAcknowledged, LifecycleSettled: view.LifecycleSettled,
		Released:    h.releasedRevision != 0,
		FollowReady: !s.frozen && c.root != nil && c.followable() && followSettled(h, view),
	}); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return Cancelled
	}
	return nil
}
func (c *Conversation) Result(ctx context.Context) (*capability.ConversationResult, error) {
	if c == nil || c.owner == nil || c.handle == nil || ctx == nil {
		return nil, Invalid
	}
	s, h := c.owner, c.handle
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if err := s.settlementAvailable(ctx); err != nil {
		return nil, err
	}
	if h.observing {
		return nil, Busy
	}
	view, err := s.queue.Snapshot(identity(h.fixed))
	if err != nil {
		return nil, err
	}
	if !view.HasResult {
		return nil, Unsettled
	}
	return &capability.ConversationResult{Binding: h.fixed, ProviderConversationID: c.providerID, ProviderUserTurnID: h.output.UserID, ProviderReplyID: h.output.ReplyID, ResultID: view.Result.ID, Requested: h.target.Selection, Observed: h.verification.Observed.Projection(), Text: h.output.Text(), Evidence: selectionEvidence(h), Phase: string(view.Phase), Outcome: string(view.Result.Outcome), Code: view.Result.Code, Complete: view.Result.Outcome == turn.Completed && h.output.Complete, Acknowledged: view.DeliveryAcknowledged}, nil
}
func (c *Conversation) Acknowledge(ctx context.Context, resultID string) error {
	if c == nil || c.owner == nil || c.handle == nil {
		return Invalid
	}
	s, h := c.owner, c.handle
	view, err := s.transition(ctx, h, Change{Action: Acknowledge, ResultID: resultID})
	if err != nil {
		return err
	}
	return s.releaseIfReady(ctx, h, *view)
}
func (s *Service) releaseIfReady(ctx context.Context, h *Handle, view turn.Snapshot) error {
	if !view.DeliveryAcknowledged || !view.LifecycleSettled || view.Result.Outcome == turn.UnknownOutcome {
		return nil
	}
	s.deps.Gate.Lock()
	released := h.releasedRevision != 0
	s.deps.Gate.Unlock()
	if released {
		return nil
	}
	_, err := s.transition(ctx, h, Change{Action: Release, Reservation: view.Reservation})
	return err
}

// Events and FrameAcknowledgement use the owning handle's exact scope; socket
// success/disconnect and result reads do not acknowledge business delivery.
func (c *Conversation) Events(ctx context.Context, after uint64) ([]stream.Frame, error) {
	if c == nil || c.owner == nil || c.handle == nil || ctx == nil {
		return nil, Invalid
	}
	s, h := c.owner, c.handle
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if err := s.settlementAvailable(ctx); err != nil {
		return nil, err
	}
	// A staged conversation has no delivery buffer yet.
	if h.staged != nil {
		return nil, turn.Transition
	}
	return h.frames.After(streamScope(h.fixed), after)
}
func (c *Conversation) AcknowledgeFrame(ctx context.Context, sequence uint64) (stream.AckStatus, error) {
	if c == nil || c.owner == nil || c.handle == nil || ctx == nil {
		return "", Invalid
	}
	s, h := c.owner, c.handle
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if err := s.settlementAvailable(ctx); err != nil {
		return "", err
	}
	if h.observing {
		return "", Busy
	}
	if h.staged != nil {
		return "", turn.Transition
	}
	return h.frames.Acknowledge(streamScope(h.fixed), sequence)
}
func streamScope(b turn.TurnBinding) stream.Scope {
	return stream.Scope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TurnID: b.TurnID, TurnGeneration: b.TurnGeneration}
}

// Resume records an explicit owner action; it does not infer readiness or Send.
// The next explicit Send still requires fresh observed selection evidence.
func (c *Conversation) Resume(ctx context.Context) error {
	if c == nil || c.owner == nil || c.handle == nil || ctx == nil {
		return Invalid
	}
	s, h := c.owner, c.handle
	s.deps.Gate.Lock()
	if err := s.settlementAvailable(ctx); err != nil {
		s.deps.Gate.Unlock()
		return err
	}
	view, err := s.queue.Snapshot(identity(h.fixed))
	s.deps.Gate.Unlock()
	if err != nil {
		return err
	}
	_, err = s.transition(ctx, h, Change{Action: Resume, Binding: view.Binding})
	return err
}

func selectionEvidence(h *Handle) selection.Evidence {
	e := selection.Evidence{Requested: h.target.Selection, Resolution: h.target.Resolution, ResolutionSource: "unknown", AdmissionSource: "unknown", ObservationSource: "unknown", PinnedSource: "configured-pinned-scope", Observed: (selection.Facts{}).Projection()}
	if h.target.Resolution != (selection.ModelResolution{}) {
		e.ResolutionSource = "configured"
	}
	if h.verification.EvidenceID != "" {
		e.Admitted = h.target.Selection
		e.AdmissionSource = "chat-policy"
		e.Observed = h.verification.Observed.Projection()
		e.ObservationSource = "field-facts"
		e.EvidenceID = h.verification.EvidenceID
	}
	return e
}

// AdmissionOwner captures the same successful lifecycle handle. The projection
// rechecks its current state on every Computer phase; this is not a new grant.
func (c *Conversation) AdmissionOwner() capability.BoundTurn {
	if c == nil || c.handle == nil {
		return nil
	}
	return c.handle
}
