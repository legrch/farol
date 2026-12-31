package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Metadata changes never dispatch browser work or retain bytes.
type step struct {
	kind       string
	quiescence turn.QuiescenceEvidence
	// apply moves the queue's candidate and answers the turn it moved.
	apply func(*turn.Queue, turn.Identity) (turn.Snapshot, error)
}

func enqueue() step {
	return step{kind: "enqueue", apply: func(q *turn.Queue, i turn.Identity) (turn.Snapshot, error) { return q.Enqueue(i) }}
}

func accept(b turn.Binding) step {
	return step{kind: "accept", apply: func(q *turn.Queue, _ turn.Identity) (turn.Snapshot, error) { return q.Accept(b) }}
}

func awaitOwner(b turn.Binding) step {
	return step{kind: "await-owner", apply: func(q *turn.Queue, _ turn.Identity) (turn.Snapshot, error) { return q.AwaitOwner(b) }}
}

func delta(b turn.Binding, sequence uint64) step {
	return step{kind: "delta", apply: func(q *turn.Queue, _ turn.Identity) (turn.Snapshot, error) { return q.Delta(b, sequence) }}
}

func acknowledge(resultID string) step {
	return step{kind: "acknowledge", apply: func(q *turn.Queue, i turn.Identity) (turn.Snapshot, error) { return q.Acknowledge(i, resultID) }}
}

func settle(evidence turn.QuiescenceEvidence) step {
	return step{kind: "settle", quiescence: evidence, apply: func(q *turn.Queue, _ turn.Identity) (turn.Snapshot, error) { return q.Settle(evidence) }}
}

func release(reservation turn.Reservation) step {
	return step{kind: "release", apply: func(q *turn.Queue, _ turn.Identity) (turn.Snapshot, error) {
		if err := q.Release(reservation); err != nil {
			return turn.Snapshot{}, err
		}
		return q.Snapshot(reservation.Identity)
	}}
}

func (h *Handle) transition(ctx context.Context, next step) (*turn.Snapshot, error) {
	s := h.owner
	m, err := s.stage(ctx, h, false, func(q *turn.Queue, before turn.Snapshot) (repo.JournalEntry, error) {
		after, err := next.apply(q, h.fixed.Identity())
		// Only the handle's own turn is journaled; the candidate is dropped.
		if err == nil && after.Identity != h.fixed.Identity() {
			err = errMismatch
		}
		return repo.JournalEntry{Binding: h.fixed, Kind: next.kind, Before: before, After: after, Quiescence: next.quiescence, Closed: h.closed}, err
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
