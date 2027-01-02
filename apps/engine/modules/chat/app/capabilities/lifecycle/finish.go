package lifecycle

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/output"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Only the observing turn can publish its staged output. Store its bytes
// before publishing the terminal journal entry.
func (h *handle) finish(ctx context.Context, binding turn.Binding, result turn.Result, payload []byte, observed *output.State) (*turn.Snapshot, error) {
	s := h.owner
	if s == nil || s.deps.Results == nil {
		return nil, domain.ErrLifecycleUnavailable
	}
	if len(payload) > s.deps.ResultBytesLimit {
		return nil, domain.ErrLifecycleInvalid
	}
	var metadata conversation.Retained
	m, err := s.stage(ctx, h, true, func(q *turn.Queue, before turn.Snapshot) (repoport.JournalEntry, error) {
		if before.HasResult {
			return repoport.JournalEntry{}, domain.ErrTurnTransition
		}
		if binding.Reservation.Identity != h.fixed.Identity() {
			return repoport.JournalEntry{}, domain.ErrLifecycleMismatch
		}
		if h.conversation != nil {
			if observed == nil || observed.Text() != string(payload) {
				return repoport.JournalEntry{}, domain.ErrLifecycleInvalid
			}
			metadata = retainedConversation(h, *observed)
			if !metadata.Valid(result, payload) {
				return repoport.JournalEntry{}, domain.ErrLifecycleInvalid
			}
		}
		after, err := q.Finish(binding, result)
		return repoport.JournalEntry{
			Binding: h.fixed,
			Kind:    journal.Finish,
			Before:  before,
			After:   after,
			Closed:  true,
		}, err
	})
	if err != nil {
		return nil, err
	}
	if err := s.effectCurrent(ctx, m); err != nil {
		return nil, err
	}
	if err := m.retainResult(ctx, result, payload, metadata); err != nil {
		return nil, err
	}
	if err := s.commit(ctx, m, true); err != nil {
		return nil, err
	}
	view := m.entry.After
	return &view, nil
}

// Retention IO occurs outside the owner gate. The store must supply a
// publication at the same physical Chat root. Late/lost replies are fenced in
// both owners; no reload or compensating Retain can make the outcome known.
func (m *mutation) retainResult(ctx context.Context, result turn.Result, payload []byte, metadata conversation.Retained) error {
	s := m.handle.owner
	request := repoport.RetainResultParams{
		Binding:      m.handle.fixed,
		Result:       result,
		Payload:      append([]byte(nil), payload...),
		Conversation: metadata,
	}
	receipt, err := s.deps.Results.RetainResult(ctx, request)
	s.deps.Gate.Lock()
	current := s.current(ctx, m)
	valid := err == nil && receipt != nil && receipt.Binding == request.Binding && receipt.Result == request.Result && receipt.Bytes == len(request.Payload) && receipt.Conversation == request.Conversation
	if valid {
		valid = receipt.Publication.Valid() && receipt.Publication.Root == s.root
	}
	if current != nil || !valid {
		s.unknown = true
		s.deps.Gate.Unlock()
		// This is the separate one-shot uncertainty marker, not a retry of
		// the original publication. Its failure never restores permission.
		_ = s.deps.Results.FenceResults(context.WithoutCancel(ctx))
		if current != nil {
			return current
		}
		return domain.ErrLifecycleUnsettled
	}
	copy := *receipt
	m.retained = &copy
	s.deps.Gate.Unlock()
	return nil
}

// Called under the owner gate with the exact staged output, before terminal
// publication. It excludes prompts, frame history and reusable Send witnesses.
func retainedConversation(h *handle, state output.State) conversation.Retained {
	if h.conversation == nil {
		return conversation.Retained{}
	}
	return conversation.Retained{
		ProviderConversationID: h.conversation.providerID,
		ProviderUserTurnID:     state.UserID(),
		ProviderReplyID:        state.ReplyID(),
		Requested:              h.target.Selection,
		Observed:               h.verification.Observed.Projection(),
		Evidence:               h.verification.Evidence(h.target.Selection, h.target.Resolution),
		Complete:               state.Complete(),
	}
}
