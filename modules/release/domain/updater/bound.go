package updater

import "time"

// Late reports whether a fixed absolute bound has passed: until itself, or the
// deadline of the step's context when bounded, even if its timer lags.
func Late(until, deadline time.Time, bounded bool, now func() time.Time) bool {
	late := !now().Before(until)
	if bounded && !now().Before(deadline) {
		late = true
	}
	return late
}
