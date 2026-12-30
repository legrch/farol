package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Metadata changes never dispatch browser work or retain bytes.
type Action string

const (
	Enqueue     Action = "enqueue"
	Accept      Action = "accept"
	AwaitOwner  Action = "await-owner"
	Delta       Action = "delta"
	Acknowledge Action = "acknowledge"
	Settle      Action = "settle"
	Release     Action = "release"
)

type Change struct {
	Action      Action
	Binding     turn.Binding
	Reservation turn.Reservation
	Sequence    uint64
	ResultID    string
	Quiescence  turn.QuiescenceEvidence
}

func (h *Handle) transition(ctx context.Context, change Change) (*turn.Snapshot, error) {
	s := h.owner
	m, err := s.stage(ctx, h, false, func(q *turn.Queue, before turn.Snapshot) (repo.JournalEntry, error) {
		after, err := apply(q, h.fixed, change)
		return repo.JournalEntry{Binding: h.fixed, Kind: string(change.Action), Before: before, After: after, Quiescence: change.Quiescence, Closed: h.closed}, err
	})
	if err != nil {
		return nil, err
	}
	if err := s.commit(ctx, m, true); err != nil {
		return nil, err
	}
	view := m.entry.After
	return &view, nil
}
