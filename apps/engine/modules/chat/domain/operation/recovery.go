package operation

import "time"

// Recover is what a restart makes of the stored record. A preview is discarded.
// An intent without a result becomes a retained unknown one: it is never sent
// again. outstanding says that the answered record still waits for delivery.
func Recover(held Record, found bool, at time.Time) (next Record, write, outstanding bool) {
	if !found {
		return held, false, false
	}
	switch held.Phase {
	case Prepared:
		return acknowledged(held, at), true, false
	case Intended:
		// Older records store the phase and the result independently.
		return recovered(held, at), true, true
	case Retained:
		return held, false, true
	}
	return held, false, false
}

// Reopen is what a start that keeps the history of an earlier one makes of the
// stored record. settled says that the next operation may take its place: nothing
// is stored or the record is acknowledged. A preview is discarded first, as by
// any restart, since its message never left. A record that may have been sent,
// or whose result was not delivered, is left as it is and is not settled.
func Reopen(held Record, found bool, at time.Time) (next Record, write, settled bool) {
	switch {
	case !found, held.Phase == Acknowledged:
		return held, false, true
	case held.Phase == Prepared:
		return acknowledged(held, at), true, true
	}
	return held, false, false
}

// Unsettled reports a stored intent without acknowledgement where the
// message may have left.
func Unsettled(held Record, found bool) bool {
	return found && (held.Phase == Intended || held.Phase == Retained) &&
		(!held.HasResult || held.Result.State == Completed || held.Result.State == OutcomeUnknown)
}

// Dismiss is what the owner's reset of the conversation makes of the stored
// record: an unsettled one is acknowledged, undelivered. One without a result is
// first kept as interrupted, so that it still says a message may have left.
// Anything else is left as it is.
func Dismiss(held Record, found bool, at time.Time) (next Record, write bool) {
	if !Unsettled(held, found) {
		return held, false
	}
	return acknowledged(recovered(held, at), at), true
}

func recovered(held Record, at time.Time) Record {
	if held.HasResult {
		held.Phase = Retained
		return held
	}
	return retained(held, Result{
		State: OutcomeUnknown,
		Code:  Interrupted,
	}, at)
}
