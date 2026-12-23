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
