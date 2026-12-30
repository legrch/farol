package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/output"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// FinishCommand is the terminal result of one bound turn and its delivery bytes.
type FinishCommand struct {
	Admission *Handle
	Binding   turn.Binding
	Result    turn.Result
	Payload   []byte
}

type FinishResult struct{ Turn turn.Snapshot }

// Finish retains the actual delivery bytes while current membership is withdrawn,
// then commits terminal metadata. A matching known retention reply is mandatory;
// byte storage is not a journal field and is never persisted by this owner.
func (s *Service) Finish(ctx context.Context, cmd FinishCommand) (*FinishResult, error) {
	view, err := s.finish(ctx, cmd.Admission, cmd.Binding, cmd.Result, cmd.Payload, nil)
	if err != nil {
		return nil, err
	}
	return &FinishResult{Turn: *view}, nil
}

// A conversation terminal is derived only from Observe's private staged state.
// The public generic Finish cannot fabricate a completed conversation envelope.
func (s *Service) finish(ctx context.Context, h *Handle, binding turn.Binding, result turn.Result, payload []byte, observed *output.State) (*turn.Snapshot, error) {
	if s == nil || s.deps.Results == nil {
		return nil, Unavailable
	}
	if len(payload) > s.deps.ResultBytesLimit {
		return nil, Invalid
	}
	var metadata conversation.Retained
	m, err := s.stage(ctx, h, true, func(q *turn.Queue, before turn.Snapshot) (repo.JournalEntry, error) {
		if before.HasResult {
			return repo.JournalEntry{}, turn.Transition
		}
		if binding.Reservation.Identity != identity(h.fixed) {
			return repo.JournalEntry{}, Mismatch
		}
		if h.conversation != nil {
			if observed == nil || observed.Text() != string(payload) {
				return repo.JournalEntry{}, Invalid
			}
			metadata = retainedConversation(h, *observed)
			if !metadata.Valid(result, payload) {
				return repo.JournalEntry{}, Invalid
			}
		}
		after, err := q.Finish(binding, result)
		return repo.JournalEntry{Binding: h.fixed, Kind: "finish", Before: before, After: after, Closed: true}, err
	})
	if err != nil {
		return nil, err
	}
	if err := s.effectCurrent(ctx, m); err != nil {
		return nil, err
	}
	bytes := append([]byte(nil), payload...)
	if err := s.retainResult(ctx, m, store.RetainRequest{Binding: h.fixed, Result: result, Payload: bytes, Conversation: metadata}); err != nil {
		return nil, err
	}
	if err := s.commit(ctx, m, true); err != nil {
		return nil, err
	}
	view := m.entry.After
	return &view, nil
}
