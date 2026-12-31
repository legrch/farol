package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// The first text serving subset has explicit bounds, with no invented usage or
// tools. A connector selection proves binding only, not a tool execution round.
const promptBytesLimit = 8192
const OutputBytesLimit = 8192

// liveConversation is minted from actual admission, never from a provider URL/ID.
// Each handle captures one logical turn; Follow returns the next owned handle.
// Earlier handles continue to read their own retained result and stream.
type liveConversation struct {
	owner                  *Capability
	input                  conversation.Input
	target                 conversation.Target
	providerID             string
	handle                 *handle
	root, previous, latest *liveConversation
	sendAuthorization      capability.SendAuthorization
}

var _ capability.StagedTurn = (*liveConversation)(nil)

// Admission returns the original binding by value, or false without an owner.
func (c *liveConversation) Admission() (turn.TurnBinding, bool) {
	if c == nil || c.owner == nil || c.handle == nil {
		return turn.TurnBinding{}, false
	}
	return c.handle.fixed, true
}

// member checks both identities under the gate. A staged turn owns its
// admission already but has no published conversation yet.
func (c *liveConversation) member() bool {
	h := c.handle
	return h.owner == c.owner && c.owner.handles[h.fixed.OperationID] == h &&
		(h.conversation == c || h.staged != nil && h.staged.conversation == c)
}

type observationKey struct{}

func (c *liveConversation) Send(ctx context.Context, deadline uint64) error {
	return known(busy(c.send(ctx, deadline)), domainlifecycle.Unavailable, client.ErrNotHandedOut)
}

func (c *liveConversation) send(ctx context.Context, deadline uint64) error {
	if c == nil || c.owner == nil || c.handle == nil || ctx == nil {
		return domainlifecycle.Invalid
	}
	s, h := c.owner, c.handle
	s.deps.Gate.Lock()
	if err := s.available(ctx); err != nil {
		s.deps.Gate.Unlock()
		return err
	}
	if !c.member() {
		s.deps.Gate.Unlock()
		return domainlifecycle.Mismatch
	}
	if h.observing {
		s.deps.Gate.Unlock()
		return domainlifecycle.Busy
	}
	prompt := h.prompt
	if prompt == "" {
		s.deps.Gate.Unlock()
		return turn.Transition
	}
	h.observing = true
	s.deps.Gate.Unlock()
	defer func() { s.deps.Gate.Lock(); h.observing = false; s.deps.Gate.Unlock() }()
	sent, err := h.send(context.WithValue(ctx, observationKey{}, h), prompt, deadline, h.fixed.OperationID)
	if err != nil {
		return err
	}
	view := sent.Turn
	if view.HasResult {
		s.deps.Gate.Lock()
		defer s.deps.Gate.Unlock()
		if !c.member() {
			return domainlifecycle.Mismatch
		}
		frames := h.frames.Clone()
		if err := h.responses(frames).Failed(h.output, view.Result.Code); err != nil {
			s.unknown = true
			return domainlifecycle.Unsettled
		}
		h.frames = frames
	}
	if sent.NotHandedOut {
		return domainlifecycle.Unavailable
	}
	return nil
}

// WithConversation exposes only content-free live state under the owning gate.
// Callbacks cannot perform IO/mutation/reentry or mint admission.
func (c *liveConversation) WithConversation(ctx context.Context, inspect func(conversation.State) error) error {
	return busy(c.withConversation(ctx, inspect))
}

func (c *liveConversation) withConversation(ctx context.Context, inspect func(conversation.State) error) error {
	if c == nil || c.owner == nil || c.handle == nil || ctx == nil || inspect == nil {
		return domainlifecycle.Invalid
	}
	s, h := c.owner, c.handle
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if !c.member() {
		return domainlifecycle.Mismatch
	}
	if err := s.settlementAvailable(ctx); err != nil {
		return err
	}
	if h.observing {
		return domainlifecycle.Busy
	}
	view, err := s.queue.Snapshot(h.fixed.Identity())
	if err != nil {
		return err
	}
	if err := inspect(conversation.State{
		Binding: h.fixed, ProviderConversationID: c.providerID, Requested: h.target.Selection,
		Prepared: view.Bound && h.releasedRevision == 0, Phase: string(view.Phase), Evidence: h.verification.Evidence(h.target.Selection, h.target.Resolution),
		HasResult:            view.HasResult,
		Unsent:               view.Unsent(),
		DeliveryAcknowledged: view.DeliveryAcknowledged, LifecycleSettled: view.LifecycleSettled,
		Released:    h.releasedRevision != 0,
		FollowReady: !s.frozen && c.root != nil && c.followable() && followSettled(h, view),
	}); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return domainlifecycle.Cancelled
	}
	return nil
}

func (c *liveConversation) Result(ctx context.Context) (*conversation.Result, error) {
	result, err := c.result(ctx)
	return result, busy(err)
}

func (c *liveConversation) result(ctx context.Context) (*conversation.Result, error) {
	if c == nil || c.owner == nil || c.handle == nil || ctx == nil {
		return nil, domainlifecycle.Invalid
	}
	s, h := c.owner, c.handle
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if !c.member() {
		return nil, domainlifecycle.Mismatch
	}
	if err := s.settlementAvailable(ctx); err != nil {
		return nil, err
	}
	if h.observing {
		return nil, domainlifecycle.Busy
	}
	view, err := s.queue.Snapshot(h.fixed.Identity())
	if err != nil {
		return nil, err
	}
	if !view.HasResult {
		return nil, domainlifecycle.Unsettled
	}
	return &conversation.Result{Binding: h.fixed, ProviderConversationID: c.providerID, ProviderUserTurnID: h.output.UserID, ProviderReplyID: h.output.ReplyID, ResultID: view.Result.ID, Requested: h.target.Selection, Observed: h.verification.Observed.Projection(), Text: h.output.Text(), Evidence: h.verification.Evidence(h.target.Selection, h.target.Resolution), Phase: string(view.Phase), Outcome: string(view.Result.Outcome), Code: view.Result.Code, Complete: view.Result.Outcome == turn.Completed && h.output.Complete, Acknowledged: view.DeliveryAcknowledged}, nil
}

// AcknowledgeResult checks the immutable admission. The journal transition
// still requires the retained result of this same handle under the owner gate.
func (c *liveConversation) AcknowledgeResult(ctx context.Context, binding turn.TurnBinding, resultID string) error {
	original, ok := c.Admission()
	if !ok {
		return domainlifecycle.Invalid
	}
	if original != binding {
		return turn.Correlation
	}
	return c.acknowledge(ctx, resultID)
}

func (c *liveConversation) acknowledge(ctx context.Context, resultID string) error {
	if c == nil || c.owner == nil || c.handle == nil {
		return domainlifecycle.Invalid
	}
	s, h := c.owner, c.handle
	s.deps.Gate.Lock()
	member := c.member()
	s.deps.Gate.Unlock()
	if !member {
		return domainlifecycle.Mismatch
	}
	view, err := h.transition(ctx, acknowledge(resultID))
	if err != nil {
		return err
	}
	return h.releaseIfReady(ctx, *view)
}
func (h *handle) releaseIfReady(ctx context.Context, view turn.Snapshot) error {
	s := h.owner
	// A turn that has no reservation has no slot to release.
	if !view.Reserved || !view.DeliveryAcknowledged || !view.LifecycleSettled || view.Result.Outcome == turn.UnknownOutcome {
		return nil
	}
	s.deps.Gate.Lock()
	released := h.releasedRevision != 0
	s.deps.Gate.Unlock()
	if released {
		return nil
	}
	_, err := h.transition(ctx, release(view.Reservation))
	return err
}

// Events and FrameAcknowledgement use the owning handle's exact scope; socket
// success/disconnect and result reads do not acknowledge business delivery.
func (c *liveConversation) Events(ctx context.Context, after uint64) ([]stream.Frame, error) {
	frames, err := c.events(ctx, after)
	return frames, busy(err)
}

func (c *liveConversation) events(ctx context.Context, after uint64) ([]stream.Frame, error) {
	if c == nil || c.owner == nil || c.handle == nil || ctx == nil {
		return nil, domainlifecycle.Invalid
	}
	s, h := c.owner, c.handle
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if !c.member() {
		return nil, domainlifecycle.Mismatch
	}
	if err := s.settlementAvailable(ctx); err != nil {
		return nil, err
	}
	// A staged conversation has no delivery buffer yet.
	if h.staged != nil {
		return nil, turn.Transition
	}
	return h.frames.After(stream.ScopeOf(h.fixed), after)
}
func (c *liveConversation) AcknowledgeFrame(ctx context.Context, sequence uint64) (stream.AckStatus, error) {
	if c == nil || c.owner == nil || c.handle == nil || ctx == nil {
		return "", domainlifecycle.Invalid
	}
	s, h := c.owner, c.handle
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if !c.member() {
		return "", domainlifecycle.Mismatch
	}
	if err := s.settlementAvailable(ctx); err != nil {
		return "", err
	}
	if h.observing {
		return "", domainlifecycle.Busy
	}
	if h.staged != nil {
		return "", turn.Transition
	}
	return h.frames.Acknowledge(stream.ScopeOf(h.fixed), sequence)
}
