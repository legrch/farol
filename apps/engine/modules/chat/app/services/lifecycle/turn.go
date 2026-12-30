package lifecycle

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Reject irrelevant fields as well as crossed route evidence before any IO.
func apply(q *turn.Queue, fixed turn.TurnBinding, c Change) (turn.Snapshot, error) {
	i := fixed.Identity()
	canonical := Change{Action: c.Action}
	switch c.Action {
	case Enqueue:
	case Accept, AwaitOwner:
		canonical.Binding = c.Binding
	case Delta:
		canonical.Binding, canonical.Sequence = c.Binding, c.Sequence
	case Acknowledge:
		canonical.ResultID = c.ResultID
	case Settle:
		canonical.Quiescence = c.Quiescence
	case Release:
		canonical.Reservation = c.Reservation
	default:
		return turn.Snapshot{}, Invalid
	}
	if canonical != c {
		return turn.Snapshot{}, Invalid
	}
	if c.Binding != (turn.Binding{}) && c.Binding.Reservation.Identity != i {
		return turn.Snapshot{}, Mismatch
	}
	if c.Quiescence != (turn.QuiescenceEvidence{}) && c.Quiescence.Binding.Reservation.Identity != i {
		return turn.Snapshot{}, Mismatch
	}
	if c.Reservation != (turn.Reservation{}) && c.Reservation.Identity != i {
		return turn.Snapshot{}, Mismatch
	}
	switch c.Action {
	case Enqueue:
		return q.Enqueue(i)
	case Accept:
		return q.Accept(c.Binding)
	case AwaitOwner:
		return q.AwaitOwner(c.Binding)
	case Delta:
		return q.Delta(c.Binding, c.Sequence)
	case Acknowledge:
		return q.Acknowledge(i, c.ResultID)
	case Settle:
		return q.Settle(c.Quiescence)
	case Release:
		if err := q.Release(c.Reservation); err != nil {
			return turn.Snapshot{}, err
		}
		return q.Snapshot(i)
	}
	return turn.Snapshot{}, Invalid
}
