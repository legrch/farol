package lifecycle

import (
	"context"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// continuation binds the original read witness to the disclosure guard.
// Its zero value cannot continue a conversation. Admission pins the view on
// its own copy so that every subsequent check uses the same predecessor.
type continuation struct {
	witness       capability.HistoryPredecessor
	authorization capability.SendAuthorization
	view          capability.HistoryPredecessorView
}

// Continue binds the observed predecessor and final guard to the new turn.
func (o Owner) Continue(ctx context.Context, witness capability.HistoryPredecessor, input conversation.Input, authorization capability.SendAuthorization) (*Conversation, error) {
	s := o.Service
	r := continuation{witness: witness, authorization: authorization}
	if s == nil || r.authorization == nil {
		return nil, Invalid
	}
	v, err := predecessorView(ctx, r.witness)
	if err != nil {
		return nil, err
	}
	b := input.Binding
	reader := capability.HistoryReadScope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerID: b.OwnerID}
	if v.CurrentScope != reader || !v.Binding.Named() || !opaque.Valid(v.ResultID) ||
		!input.Resumes(v.Binding, v.Requested, v.Observed, v.Evidence) {
		return nil, errMismatch
	}
	r.view = v
	target := input.After(v.ProviderConversationID, v.ProviderUserTurnID, v.ProviderReplyID)
	return s.createConversationFrom(ctx, input, target, nil, r.authorize, &r)
}

// Ordinary new/follow intent digests retain their existing representation.
// Retained lineage is bound to the new turn without serializing its payload.
func (s *Service) conversationDigest(binding turn.TurnBinding, target conversation.Target, prompt string, r *continuation) (string, error) {
	if r == nil {
		return s.intentDigest(binding, target, prompt)
	}
	if s.deps.IntentDigests == nil || s.deps.Codec == nil {
		return "", Invalid
	}
	bytes, err := s.deps.Codec.RetainedIntent(binding, target, prompt, r.view)
	if err != nil {
		return "", Invalid
	}
	return s.deps.IntentDigests.Digest(bytes)
}

type retainedSendCurrent struct {
	retained *continuation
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
			callbackErr = errMismatch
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

func (r *continuation) authorize(ctx context.Context, current capability.SendCurrent) error {
	if err := r.current(ctx); err != nil {
		return err
	}
	// Authorization may qualify Computer outside the read gate. Only its
	// final synchronous capability callback nests reader -> Chat guards.
	if err := r.authorization(ctx, &retainedSendCurrent{retained: r, current: current}); err != nil {
		return err
	}
	// A consumer may yield after its last capability callback. Refuse a
	// withdrawal observed before it returns to the dispatch owner.
	return r.current(ctx)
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

func (r *continuation) current(ctx context.Context) error {
	if r == nil {
		return nil
	}
	v, err := predecessorView(ctx, r.witness)
	if err != nil {
		return err
	}
	if v != r.view {
		return errMismatch
	}
	return nil
}

func sameRetained(a, b *continuation) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.view == b.view
}
