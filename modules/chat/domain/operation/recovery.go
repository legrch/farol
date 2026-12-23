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
		return retained(held, Result{State: OutcomeUnknown, Code: Interrupted}, at), true, true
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

// Obligation is what a record makes an update of the product wait for.
type Obligation uint8

const (
	NoObligation Obligation = iota
	// DispatchPrepared: a preview may still be sent.
	DispatchPrepared
	// DeliveryPending: a Send may have happened and its result is undelivered.
	DeliveryPending
)

// Obligation of the record.
func (r Record) Obligation() Obligation {
	switch r.Phase {
	case Prepared:
		return DispatchPrepared
	case Intended, Retained:
		return DeliveryPending
	}
	return NoObligation
}

// Diagnostic reports a deep-test result that the installed updater may leave in
// the retained history: known, and with nothing of attachments.
func (r Record) Diagnostic() bool {
	if r.Kind != Readonly || r.Phase != Retained || !r.HasResult ||
		r.Result.Attachments != 0 || r.Result.Bytes != 0 || r.Result.Cleanup != NoCleanup {
		return false
	}
	switch r.Result.State {
	case Completed, FailedBeforeSubmit, NotAuthenticated:
		return true
	}
	return false
}

// Unsettled reports that the operation of the shared journal may have made a
// conversation that nobody took delivery of: its intent is stored, it is not
// acknowledged and nothing says that no message left.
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
	if !held.HasResult {
		held = retained(held, Result{State: OutcomeUnknown, Code: Interrupted}, at)
	}
	return acknowledged(held, at), true
}
