package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Metadata changes never dispatch browser work or retain bytes.
type action string

const (
	actionEnqueue     action = "enqueue"
	actionAccept      action = "accept"
	actionAwaitOwner  action = "await-owner"
	actionDelta       action = "delta"
	actionAcknowledge action = "acknowledge"
	actionSettle      action = "settle"
	actionRelease     action = "release"
)

type change struct {
	Action      action
	Binding     turn.Binding
	Reservation turn.Reservation
	Sequence    uint64
	ResultID    string
	Quiescence  turn.QuiescenceEvidence
}

func (h *Handle) transition(ctx context.Context, c change) (*turn.Snapshot, error) {
	s := h.owner
	m, err := s.stage(ctx, h, false, func(q *turn.Queue, before turn.Snapshot) (repo.JournalEntry, error) {
		after, err := apply(q, h.fixed, c)
		return repo.JournalEntry{Binding: h.fixed, Kind: string(c.Action), Before: before, After: after, Quiescence: c.Quiescence, Closed: h.closed}, err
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
