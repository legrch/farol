package lifecycle

import (
	"context"
	"errors"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Create returns the admitted turn even when its queueing failed.
func (s *Capability) Create(ctx context.Context, input conversation.Input) (capability.LiveConversation, error) {
	created, err := s.createConversation(ctx, input, nil)
	if created == nil {
		return nil, err
	}
	return created, err
}

func (s *Capability) createConversation(ctx context.Context, input conversation.Input, authorization capability.SendAuthorization) (*liveConversation, error) {
	target := conversation.Target{Mode: conversation.NewSaved, Required: input.Required, Selection: input.Selection, Resolution: input.Resolution}
	return s.createConversationFrom(ctx, input, target, nil, authorization)
}

func (s *Capability) createConversationFrom(ctx context.Context, input conversation.Input, target conversation.Target, previous *liveConversation, authorization capability.SendAuthorization) (*liveConversation, error) {
	if s == nil || ctx == nil || !target.Valid() || input.Selection != target.Selection || len(input.Prompt) == 0 || len(input.Prompt) > promptBytesLimit || !utf8.ValidString(input.Prompt) {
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
	s.deps.Gate.Lock()
	if err := s.available(ctx); err != nil {
		s.deps.Gate.Unlock()
		return nil, err
	}
	if h := s.handles[input.Binding.OperationID]; h != nil {
		defer s.deps.Gate.Unlock()
		if !h.replays(input.Binding, digest, &liveConversation{target: target, sendAuthorization: authorization}) {
			return nil, turn.Conflict
		}
		// Exact known replay keeps the original guard and performs no new Send.
		// Nothing here queues the turn, so an unqueued one is never a success.
		return h.conversation, h.unqueued
	}
	s.deps.Gate.Unlock()
	c := &liveConversation{owner: s, input: input, target: target, previous: previous, sendAuthorization: authorization}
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
	_, err = h.transition(ctx, enqueue())
	if err != nil {
		return c, s.keepUnqueued(h, err)
	}
	return c, nil
}

// keepUnqueued records the answer an exact replay repeats and returns it. A
// queueing already published by another writer stays. The creator gives up
// here, so another write that held the owner is not reported as Busy: that
// would promise a queueing that nobody is doing.
func (s *Capability) keepUnqueued(h *handle, err error) error {
	if errors.Is(err, domainlifecycle.Busy) {
		err = domainlifecycle.Unavailable
	}
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if h.unqueued != nil {
		h.unqueued = err
	}
	return err
}
func (s *Capability) intentDigest(binding turn.TurnBinding, target conversation.Target, prompt string) (string, error) {
	if s.deps.IntentDigests == nil || s.deps.Codec == nil {
		return "", domainlifecycle.Unavailable
	}
	bytes, err := s.deps.Codec.TurnIntent(binding, target, prompt)
	if err != nil {
		return "", domainlifecycle.Invalid
	}
	digest, err := s.deps.IntentDigests.Digest(bytes)
	if err != nil {
		return "", domainlifecycle.Invalid
	}
	return digest, nil
}
