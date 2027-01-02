package lifecycle

import (
	"context"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
)

// Stage binds the guard to the original bare admission. Only Confirm can
// queue it after the consumer has finished its own checks.
func (h *handle) Stage(ctx context.Context, input conversation.Input, authorization capabilityport.SendAuthorization) (capabilityport.StagedTurn, error) {
	if authorization == nil {
		return nil, domain.ErrLifecycleInvalid
	}
	if h == nil || h.owner == nil || ctx == nil {
		return nil, domain.ErrLifecycleInvalid
	}
	s := h.owner
	if input.Binding != h.fixed {
		return nil, domain.ErrLifecycleMismatch
	}
	target := conversation.Target{
		Mode:       conversation.NewSaved,
		Required:   input.Required,
		Selection:  input.Selection,
		Resolution: input.Resolution,
	}
	if !target.Valid() || len(input.Prompt) == 0 || len(input.Prompt) > promptBytesLimit || !utf8.ValidString(input.Prompt) {
		return nil, domain.ErrLifecycleInvalid
	}
	if s.deps.ResultBytesLimit < OutputBytesLimit {
		return nil, domain.ErrLifecycleUnavailable
	}
	if s.deps.Browser == nil {
		return nil, domain.ErrLifecycleUnavailable
	}
	digest, err := s.intentDigest(input.Binding, target, input.Prompt)
	if err != nil {
		return nil, err
	}
	s.deps.Gate.Lock()
	if s.handles[h.fixed.OperationID] != h {
		s.deps.Gate.Unlock()
		return nil, domain.ErrLifecycleMismatch
	}
	if err := s.available(ctx); err != nil {
		s.deps.Gate.Unlock()
		return nil, err
	}
	if c := h.conversation; c != nil {
		if !h.readPromoted {
			s.deps.Gate.Unlock()
			return nil, domain.ErrTurnTransition
		}
		if h.digest != digest || h.target != target {
			s.deps.Gate.Unlock()
			return nil, domain.ErrTurnConflict
		}
		s.deps.Gate.Unlock()
		return c, nil
	}
	if staged := h.staged; staged != nil {
		if staged.digest != digest || staged.conversation.target != target {
			s.deps.Gate.Unlock()
			return nil, domain.ErrTurnConflict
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
	c := &liveConversation{
		owner:             s,
		input:             input,
		target:            target,
		handle:            h,
		sendAuthorization: authorization,
	}
	c.root = c
	h.staged = &stagedConversation{
		conversation: c,
		digest:       digest,
		frames:       frames,
	}
	s.deps.Gate.Unlock()
	return c, nil
}
