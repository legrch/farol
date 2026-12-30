package lifecycle

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Reject irrelevant fields as well as crossed route evidence before any IO.
func apply(q *turn.Queue, fixed turn.TurnBinding, c change) (turn.Snapshot, error) {
	i := fixed.Identity()
	canonical := change{Action: c.Action}
	switch c.Action {
	case actionEnqueue:
	case actionAccept, actionAwaitOwner:
		canonical.Binding = c.Binding
	case actionDelta:
		canonical.Binding, canonical.Sequence = c.Binding, c.Sequence
	case actionAcknowledge:
		canonical.ResultID = c.ResultID
	case actionSettle:
		canonical.Quiescence = c.Quiescence
	case actionRelease:
		canonical.Reservation = c.Reservation
	default:
		return turn.Snapshot{}, Invalid
	}
	if canonical != c {
		return turn.Snapshot{}, Invalid
	}
	if c.Binding != (turn.Binding{}) && c.Binding.Reservation.Identity != i {
		return turn.Snapshot{}, errMismatch
	}
	if c.Quiescence != (turn.QuiescenceEvidence{}) && c.Quiescence.Binding.Reservation.Identity != i {
		return turn.Snapshot{}, errMismatch
	}
	if c.Reservation != (turn.Reservation{}) && c.Reservation.Identity != i {
		return turn.Snapshot{}, errMismatch
	}
	switch c.Action {
	case actionEnqueue:
		return q.Enqueue(i)
	case actionAccept:
		return q.Accept(c.Binding)
	case actionAwaitOwner:
		return q.AwaitOwner(c.Binding)
	case actionDelta:
		return q.Delta(c.Binding, c.Sequence)
	case actionAcknowledge:
		return q.Acknowledge(i, c.ResultID)
	case actionSettle:
		return q.Settle(c.Quiescence)
	case actionRelease:
		if err := q.Release(c.Reservation); err != nil {
			return turn.Snapshot{}, err
		}
		return q.Snapshot(i)
	}
	return turn.Snapshot{}, Invalid
}
