package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/output"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// AdmitCommand is one new turn's route correlation and intent digest.
type AdmitCommand struct {
	Binding turn.TurnBinding
	Digest  string
}

// AdmitResult is the live handle only this owner mints.
type AdmitResult struct{ Admission *Handle }

func (s *Service) Admit(ctx context.Context, cmd AdmitCommand) (*AdmitResult, error) {
	h, err := s.admit(ctx, cmd.Binding, cmd.Digest, nil)
	if err != nil {
		return nil, err
	}
	return &AdmitResult{Admission: h}, nil
}

func (s *Service) admit(ctx context.Context, binding turn.TurnBinding, digest string, conversation *Conversation) (*Handle, error) {
	if s == nil || ctx == nil {
		return nil, Invalid
	}
	if !validBinding(binding) || binding.ProfileID != s.scope.ProfileID || binding.BackendGeneration != s.scope.BackendGeneration {
		return nil, Mismatch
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
				return nil, turn.Conflict
			}
			return existing, nil
		}
		if existing.fixed != binding || existing.digest != digest || existing.closed {
			return nil, turn.Conflict
		}
		return existing, nil
	}
	if conversation != nil && conversation.previous != nil && !conversation.previous.followable() {
		s.deps.Gate.Unlock()
		return nil, turn.Conflict
	}
	if conversation != nil && conversation.retained != nil && conversation.previous == nil {
		if _, exists := s.providerOwners[conversation.target.ConversationID]; exists {
			s.deps.Gate.Unlock()
			return nil, turn.Conflict
		}
	}
	candidate := s.queue.Clone()
	after, err := candidate.Admit(identity(binding), digest)
	if err != nil {
		s.deps.Gate.Unlock()
		return nil, err
	}
	h := &Handle{owner: s, fixed: binding, digest: digest}
	if conversation != nil {
		h.conversation, h.target, h.prompt = conversation, conversation.target, conversation.input.Prompt
		h.sendAuthorization = conversation.sendAuthorization
		conversation.input.Prompt = ""
		conversation.handle = h
		h.unqueued = Busy
		h.output = output.New(OutputBytesLimit, conversation.target.PreviousUserTurnID, conversation.target.PreviousReplyID)
		h.frames, err = stream.New(streamScope(binding), stream.DefaultLimits())
		if err != nil {
			s.deps.Gate.Unlock()
			return nil, err
		}
	}
	m := s.begin(candidate, h, repo.JournalEntry{Binding: binding, Kind: "admit", After: after, IntentDigest: digest})
	s.deps.Gate.Unlock()
	if err := s.commit(ctx, m, true); err != nil {
		return nil, err
	}
	return h, nil
}
