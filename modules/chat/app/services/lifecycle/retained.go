package lifecycle

import (
	"context"
	"encoding/json"

	"github.com/legrch/farol/modules/chat/app/ports/capability"
	"github.com/legrch/farol/modules/chat/domain/approval"
	"github.com/legrch/farol/modules/chat/domain/conversation"
	"github.com/legrch/farol/modules/chat/domain/selection"
	"github.com/legrch/farol/modules/chat/domain/turn"
	opaque "github.com/legrch/farol/pkg/kernel/domain/id"
)

// A retained continuation keeps provenance and its original read witness apart
// from the mandatory fresh disclosure guard. It restores no live handle.
type retainedContinuation struct {
	witness capability.HistoryPredecessor
	view    capability.HistoryPredecessorView
}

func predecessorView(ctx context.Context, witness capability.HistoryPredecessor) (capability.HistoryPredecessorView, error) {
	var view capability.HistoryPredecessorView
	if ctx == nil || witness == nil {
		return view, Invalid
	}
	calls := 0
	err := witness.WithCurrent(ctx, func(v capability.HistoryPredecessorView) error {
		calls++
		view = v
		return nil
	})
	if err != nil {
		return capability.HistoryPredecessorView{}, err
	}
	if calls != 1 || ctx.Err() != nil {
		return capability.HistoryPredecessorView{}, Unavailable
	}
	return view, nil
}

func (r *retainedContinuation) current(ctx context.Context) error {
	if r == nil {
		return nil
	}
	v, err := predecessorView(ctx, r.witness)
	if err != nil {
		return err
	}
	if v != r.view {
		return Mismatch
	}
	return nil
}

func sameRetained(a, b *retainedContinuation) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.view == b.view
}

// ContinueConversationCommand continues a retained predecessor. The witness and
// the authorization of the one send are both required.
type ContinueConversationCommand struct {
	Witness       capability.HistoryPredecessor
	Input         capability.ConversationInput
	Authorization capability.SendAuthorization
}

// ContinueConversationResult accompanies an error too: a turn that was admitted
// but not queued stays owned by its caller.
type ContinueConversationResult struct{ Conversation *Conversation }

// ContinueConversation creates a new turn for one verified retained provider
// conversation. A caller-supplied view or provider ID cannot replace the witness.
// Existing CID ownership and uncertain journal writes remain owned by admit.
func (s *Service) ContinueConversation(ctx context.Context, cmd ContinueConversationCommand) (*ContinueConversationResult, error) {
	witness, input, authorization := cmd.Witness, cmd.Input, cmd.Authorization
	if s == nil || authorization == nil {
		return nil, Invalid
	}
	v, err := predecessorView(ctx, witness)
	if err != nil {
		return nil, err
	}
	b, old := input.Binding, v.Binding
	if !validBinding(old) || v.CurrentScope != (capability.HistoryReadScope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerID: b.OwnerID}) || old.ProfileID != b.ProfileID || old.OwnerID != b.OwnerID || old.BackendGeneration == b.BackendGeneration || old.OperationID == b.OperationID || old.TurnID == b.TurnID || !opaque.Valid(v.ResultID) || input.Selection != v.Requested || v.Evidence.Requested != v.Requested || v.Evidence.Observed != v.Observed {
		return nil, Mismatch
	}
	// Recovery preserves the original configured mapping just like Follow.
	// Zero remains unknown; a new request cannot invent or discard provenance.
	if input.Resolution != v.Evidence.Resolution {
		return nil, Mismatch
	}
	// The old record has no Required mask. A known effort observation cannot be
	// weakened to optional; models without an effort control remain supported.
	minimum := selection.RequiredControls{Model: true, Effort: v.Observed.Effort.Known(), Mode: v.Requested.Mode != "", Connector: v.Requested.ToolsEnabled}
	if !v.Observed.Matches(v.Requested, minimum) || !input.Required.Valid(input.Selection) || (minimum.Effort && !input.Required.Effort) {
		return nil, Mismatch
	}
	r := &retainedContinuation{witness: witness, view: v}
	target := conversation.Target{Mode: conversation.OwnedSaved, Required: input.Required, ConversationID: v.ProviderConversationID, PreviousUserTurnID: v.ProviderUserTurnID, PreviousReplyID: v.ProviderReplyID, Selection: input.Selection, Resolution: input.Resolution}
	guard := func(ctx context.Context, current capability.SendCurrent) error {
		if err := r.current(ctx); err != nil {
			return err
		}
		// Authorization may qualify Computer outside the read gate. Only its
		// final synchronous capability callback nests reader -> Chat guards.
		if err := authorization(ctx, &retainedSendCurrent{retained: r, current: current}); err != nil {
			return err
		}
		// A consumer may yield after its last capability callback. Refuse a
		// withdrawal observed before it returns to the dispatch owner.
		return r.current(ctx)
	}
	c, err := s.createConversationFrom(ctx, input, target, nil, guard, r)
	if c == nil {
		return nil, err
	}
	return &ContinueConversationResult{Conversation: c}, err
}

// Ordinary new/follow intent digests retain their existing representation.
// Retained lineage is bound to the new turn without serializing its payload.
func (s *Service) conversationDigest(binding turn.TurnBinding, target conversation.Target, prompt string, r *retainedContinuation) (string, error) {
	if r == nil {
		return s.intentDigest(binding, target, prompt)
	}
	bytes, err := json.Marshal(struct {
		Version     int
		Binding     turn.TurnBinding
		Target      conversation.Target
		Prompt      string
		Predecessor capability.HistoryPredecessorView
	}{2, binding, target, prompt, r.view})
	if err != nil || s.deps.IntentDigests == nil {
		return "", Invalid
	}
	return s.deps.IntentDigests.Digest(bytes)
}

type retainedSendCurrent struct {
	retained *retainedContinuation
	current  capability.SendCurrent
}

func (c *retainedSendCurrent) inspect(ctx context.Context, callback func() error) (err error) {
	if c == nil || c.current == nil {
		return Invalid
	}
	defer func() {
		if err != nil {
			// A refused retained check must invalidate any earlier selection,
			// even if it never reached Chat or the consumer ignores this error.
			// Cleanup runs after the witness releases its gates; keep the failure.
			_ = c.current.WithCurrent(ctx, nil)
		}
	}()
	if c.retained == nil || callback == nil {
		return Invalid
	}
	calls := 0
	var callbackErr error
	err = c.retained.witness.WithCurrent(ctx, func(v capability.HistoryPredecessorView) error {
		calls++
		if calls != 1 || v != c.retained.view {
			callbackErr = Mismatch
			return callbackErr
		}
		callbackErr = callback()
		return callbackErr
	})
	if err != nil {
		return err
	}
	if calls != 1 || ctx == nil || ctx.Err() != nil {
		return Unavailable
	}
	return callbackErr
}

func (c *retainedSendCurrent) WithCurrent(ctx context.Context, inspect func(turn.TurnBinding) error) error {
	return c.inspect(ctx, func() error { return c.current.WithCurrent(ctx, inspect) })
}

func (c *retainedSendCurrent) AccountSnapshot(ctx context.Context) (approval.AccountObservation, error) {
	var out approval.AccountObservation
	err := c.inspect(ctx, func() error {
		var err error
		out, err = c.current.AccountSnapshot(ctx)
		return err
	})
	if err != nil {
		return approval.AccountObservation{}, err
	}
	return out, nil
}
