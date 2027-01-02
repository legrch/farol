package turn

import "github.com/legrch/farol/apps/engine/modules/chat/domain"

// Snapshot is an Activity projection. Reading or rendering it acknowledges nothing.
type Snapshot struct {
	Identity             Identity
	Phase                Phase
	Reserved             bool
	Reservation          Reservation
	Bound                bool
	Binding              Binding
	SendIntent           bool
	Accepted             bool
	DeltaCount           uint64
	LastSequence         uint64
	OutstandingCallID    string // no program requests a call now; stored journals hold it
	HasResult            bool
	Result               Result
	DeliveryAcknowledged bool
	LifecycleSettled     bool
}

// Live reports whether the turn is still under way. An unknown effect is
// Unsettled; a phase that disagrees with the presence of a result is Invalid.
func (s Snapshot) Live() (bool, error) {
	if s.Phase == Unknown || (s.HasResult && s.Result.Outcome == UnknownOutcome) {
		return false, domain.ErrTurnUnsettled
	}
	switch s.Phase {
	case Admitted, Pending, Running, AwaitingOwner:
		if s.HasResult {
			return false, domain.ErrTurnInvalid
		}
		return true, nil
	case ResultReady, Delivered, Cancelled:
		if !s.HasResult {
			return false, domain.ErrTurnInvalid
		}
		return false, nil
	default:
		return false, domain.ErrTurnInvalid
	}
}

// NotSent is the code of a turn that Failed because its page is known not to have
// sent the message.
const NotSent = "SEND_NOT_SENT"

// Followable reports a completed turn that was delivered and settled, with no
// call left open.
func (s Snapshot) Followable() bool {
	return s.HasResult && s.Result.Outcome == Completed && s.DeliveryAcknowledged && s.LifecycleSettled && s.OutstandingCallID == ""
}

// Bare reports an admission that nothing has moved yet: not queued, without a
// page, a Send, a result or an outstanding call.
func (s Snapshot) Bare() bool {
	return s.Phase == Admitted && !s.Reserved && !s.Bound && !s.SendIntent && !s.HasResult && s.OutstandingCallID == ""
}

// Unsent reports whether the turn ended without its message: it was cancelled
// before its Send, or its page is known not to have sent it. A turn that was
// accepted was sent, whatever its result says.
func (s Snapshot) Unsent() bool {
	return s.HasResult && !s.Accepted &&
		(s.Result.Outcome == CancelledOutcome || s.Result.Outcome == Failed && s.Result.Code == NotSent)
}

func (t Turn) Snapshot() Snapshot {
	return Snapshot{
		Identity:             t.identity(),
		Phase:                t.phase,
		Reserved:             t.reserved,
		Reservation:          t.reservation,
		Bound:                t.bound,
		Binding:              t.binding,
		SendIntent:           t.question.Sent(),
		Accepted:             t.accepted,
		DeltaCount:           t.deltaCount,
		LastSequence:         t.lastSequence,
		OutstandingCallID:    t.callID,
		HasResult:            t.hasResult,
		Result:               t.result,
		DeliveryAcknowledged: t.acknowledged,
		LifecycleSettled:     t.settled,
	}
}
