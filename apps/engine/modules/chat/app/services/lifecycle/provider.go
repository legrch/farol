package lifecycle

import (
	"context"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Only Observe's correlated Accepted branch can adopt a provider identity.
// The exact old physical binding is retained in Before; After binds CID once.
func (h *Handle) acceptProvider(ctx context.Context, b turn.Binding, cid string) (*turn.Snapshot, error) {
	s := h.owner
	if h.target.Mode != conversation.NewSaved || !opaque.Valid(cid) {
		return nil, errMismatch
	}
	m, err := s.stage(ctx, h, false, func(q *turn.Queue, before turn.Snapshot) (repo.JournalEntry, error) {
		if _, exists := s.providerOwners[cid]; exists {
			return repo.JournalEntry{}, errMismatch
		}
		after, err := q.AcceptConversation(b, cid)
		return repo.JournalEntry{Binding: h.fixed, Kind: "accept", Before: before, After: after}, err
	})
	if err != nil {
		return nil, err
	}
	if err = s.commit(ctx, m, true); err != nil {
		return nil, err
	}
	view := m.entry.After
	return &view, nil
}
