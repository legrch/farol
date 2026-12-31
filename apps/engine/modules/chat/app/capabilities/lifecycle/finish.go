package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/output"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Only the observing turn can publish its staged output. Store its bytes
// before publishing the terminal journal entry.
func (h *handle) finish(ctx context.Context, binding turn.Binding, result turn.Result, payload []byte, observed *output.State) (*turn.Snapshot, error) {
	s := h.owner
	if s == nil || s.deps.Results == nil {
		return nil, domainlifecycle.Unavailable
	}
	if len(payload) > s.deps.ResultBytesLimit {
		return nil, domainlifecycle.Invalid
	}
	var metadata conversation.Retained
	m, err := s.stage(ctx, h, true, func(q *turn.Queue, before turn.Snapshot) (repo.JournalEntry, error) {
		if before.HasResult {
			return repo.JournalEntry{}, turn.Transition
		}
		if binding.Reservation.Identity != h.fixed.Identity() {
			return repo.JournalEntry{}, domainlifecycle.Mismatch
		}
		if h.conversation != nil {
			if observed == nil || observed.Text() != string(payload) {
				return repo.JournalEntry{}, domainlifecycle.Invalid
			}
			metadata = retainedConversation(h, *observed)
			if !metadata.Valid(result, payload) {
				return repo.JournalEntry{}, domainlifecycle.Invalid
			}
		}
		after, err := q.Finish(binding, result)
		return repo.JournalEntry{Binding: h.fixed, Kind: journal.Finish, Before: before, After: after, Closed: true}, err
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
