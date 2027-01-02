package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/output"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Admit opens a bare read intent on this owner. A caller keeps the original
// object across steps. No command, result or journal entry can recreate it.
func (s *Capability) Admit(ctx context.Context, params capabilityport.AdmitParams) (capabilityport.ReadTurn, error) {
	h, err := s.admit(ctx, params.Binding, params.Digest, nil)
	if h == nil {
		return nil, err
	}
	return h, err
}

func (s *Capability) admit(ctx context.Context, binding turn.TurnBinding, digest string, conversation *liveConversation) (*handle, error) {
	if s == nil || ctx == nil {
		return nil, domain.ErrLifecycleInvalid
	}
	if !binding.Named() || binding.ProfileID != s.scope.ProfileID || binding.BackendGeneration != s.scope.BackendGeneration {
		return nil, domain.ErrLifecycleMismatch
	}
	s.deps.Gate.Lock()
	if err := s.available(ctx); err != nil {
		s.deps.Gate.Unlock()
		return nil, err
	}
	if existing := s.handles[binding.OperationID]; existing != nil {
		defer s.deps.Gate.Unlock()
		if conversation != nil {
			if !existing.replays(binding, digest, conversation) {
				return nil, domain.ErrTurnConflict
			}
			return existing, nil
		}
		if existing.fixed != binding || existing.digest != digest || existing.closed {
			return nil, domain.ErrTurnConflict
		}
		return existing, nil
	}
	if conversation != nil && conversation.previous != nil && (!conversation.previous.member() || !conversation.previous.followable()) {
		s.deps.Gate.Unlock()
		return nil, domain.ErrTurnConflict
	}
	candidate := s.queue.Clone()
	after, err := candidate.Admit(binding.Identity(), digest)
	if err != nil {
		s.deps.Gate.Unlock()
		return nil, err
	}
	h := &handle{
		owner:  s,
		fixed:  binding,
		digest: digest,
	}
	if conversation != nil {
		h.conversation, h.target, h.prompt = conversation, conversation.target, conversation.input.Prompt
		h.sendAuthorization = conversation.sendAuthorization
		conversation.input.Prompt = ""
		conversation.handle = h
		h.unqueued = domain.ErrLifecycleBusy
		h.output = output.New(OutputBytesLimit, conversation.target.PreviousUserTurnID, conversation.target.PreviousReplyID)
		h.frames, err = stream.New(stream.ScopeOf(binding), stream.DefaultLimits())
		if err != nil {
			s.deps.Gate.Unlock()
			return nil, err
		}
	}
	m := s.begin(candidate, h, repoport.JournalEntry{
		Binding:      binding,
		Kind:         journal.Admit,
		After:        after,
		IntentDigest: digest,
	})
	s.deps.Gate.Unlock()
	if err := s.commit(ctx, m, true); err != nil {
		return nil, err
	}
	return h, nil
}
