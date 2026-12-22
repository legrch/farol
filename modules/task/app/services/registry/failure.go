package registry

import "github.com/legrch/farol/pkg/kernel/domain/failure"

// The refusals this service decides; the rules of a change refuse with the
// domain's errors. The codes are the desktop app's own words where it has one.
var (
	// ErrUnavailable: the change needs a state that is not open, can no longer be
	// changed or was not saved. Nothing changed.
	ErrUnavailable = failure.New(failure.Refused, "TASK_STATE_UNAVAILABLE")
	// ErrUnready: Open has no state directory, or cannot read what it holds.
	ErrUnready = failure.New(failure.Unavailable, "TASK_STATE_UNAVAILABLE")
	// ErrExcluded: an update holds the promotion lease, or took it over.
	ErrExcluded = failure.New(failure.Refused, "TASK_ROUTE_UNAVAILABLE")
	// ErrDraining: the service was drained and takes no new work.
	ErrDraining = failure.New(failure.Refused, "TASK_OPERATION_IN_PROGRESS")
	// ErrUnconfirmed: the change may be stored. It is not published, and no later
	// change is taken until a restart reads the file.
	ErrUnconfirmed = failure.New(failure.Unknown, "TASK_STATE_UNCONFIRMED")
)
