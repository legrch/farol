package lifecycle

import (
	"context"
	"errors"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Create returns the admitted turn even when its queueing failed.
func (o Owner) Create(ctx context.Context, input conversation.Input) (*Conversation, error) {
	return o.createConversation(ctx, input, nil)
}

func (s *Service) createConversation(ctx context.Context, input conversation.Input, authorization capability.SendAuthorization) (*Conversation, error) {
	target := conversation.Target{Mode: conversation.NewSaved, Required: input.Required, Selection: input.Selection, Resolution: input.Resolution}
	return s.createConversationFrom(ctx, input, target, nil, authorization, nil)
}

func (s *Service) createConversationFrom(ctx context.Context, input conversation.Input, target conversation.Target, previous *Conversation, authorization capability.SendAuthorization, retained *continuation) (*Conversation, error) {
	if s == nil || ctx == nil || !target.Valid() || input.Selection != target.Selection || len(input.Prompt) == 0 || len(input.Prompt) > promptBytesLimit || !utf8.ValidString(input.Prompt) {
		return nil, Invalid
	}
	if s.deps.IntentDigests == nil || s.deps.ResultBytesLimit < OutputBytesLimit {
		return nil, Unavailable
	}
	if s.deps.Browser == nil {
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
	_, err = h.transition(ctx, change{Action: actionEnqueue})
	if err != nil {
		return c, s.keepUnqueued(h, err)
	}
	return c, nil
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
