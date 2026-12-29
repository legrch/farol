package registry

import "github.com/legrch/farol/apps/engine/kernel/domain/failure"

// The refusals this service decides; the rules of a change refuse with the
// domain's errors. The codes are the desktop app's own words where it has one.
var (
	// ErrUnavailable: the change needs a state that is not open, can no longer be
	// changed or was not saved. Nothing changed.
	ErrUnavailable = failure.New(failure.Refused, "TASK_STATE_UNAVAILABLE")
	// ErrUnready: Open has no state directory, or cannot read what it holds.
	ErrUnready = failure.New(failure.Unavailable, "TASK_STATE_UNAVAILABLE")
	// ErrExcluded: another process holds the admission lease or took it over.
	ErrExcluded = failure.New(failure.Refused, "TASK_ROUTE_UNAVAILABLE")
	// ErrIdentity: an identity the caller brought cannot be a task's, or cannot
	// be carried back as it is.
	ErrIdentity = failure.New(failure.Refused, "TASK_IDENTITY_INVALID")
	// ErrDraining: the service was drained and takes no new work.
	ErrDraining = failure.New(failure.Refused, "TASK_OPERATION_IN_PROGRESS")
	// ErrUnconfirmed: the change may be stored. It is not published, and no later
	// change is taken until a restart reads the file.
	ErrUnconfirmed = failure.New(failure.Unknown, "TASK_STATE_UNCONFIRMED")
)
