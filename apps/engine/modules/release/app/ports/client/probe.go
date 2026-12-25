package client

import (
	"context"
	"time"
)

// A process snapshot grants no execution, termination or admission authority.
type ProcessPresence uint8

const (
	ProcessUnknown ProcessPresence = iota
	ProcessAbsent
	ProcessPresent
)

// Present carries the existing opaque ps lstart token; absent carries no token.
// Unknown and malformed observations must never establish absence.
type ProcessObservation struct {
	Presence ProcessPresence
	Start    string
}

// Implementations bind the target PID before Observe. until is the original
// nonzero absolute deadline; observation and cleanup never renew authority.
// Only an explicit positively established ProcessAbsent can prove absence.
// Implementations retain the exact original observation child, perform no
// target-process control, and disclose only bounded validated observations.
// Trusted composition supplies non-panicking, non-typed-nil implementations;
// pure app constructors do not inspect runtime object identity.
type ProcessProbe interface {
	Observe(context.Context, time.Time) (ProcessObservation, error)
	// Absent reports that the kernel answered "no such process" for the bound
	// PID just now. It does not depend on an earlier observation having
	// succeeded; false proves nothing.
	Absent() bool
}

// UpdaterProbe observes one process and joins that original observation.
type UpdaterProbe interface {
	ProcessProbe
	Join() error
}
