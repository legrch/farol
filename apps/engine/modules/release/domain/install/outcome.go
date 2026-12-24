package install

// MoveOutcome is what a failed namespace move reports about its effect:
// whether it carries a move Failure, whether that Failure is uncertain, and
// whether a context cancellation or deadline is part of the error.
type MoveOutcome struct{ Failure, Uncertain, Canceled bool }

// KnownNoEffect reports a move failure that certainly changed nothing. A
// Failure decides: an uncertain one is never a known refusal, even with a
// cancellation beside it. Without a Failure, only a bare cancellation, which
// the move returns before dispatch, is known no effect.
func KnownNoEffect(o MoveOutcome) bool {
	if o.Failure {
		return !o.Uncertain
	}
	return o.Canceled
}
