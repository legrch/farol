package audit

// The core's own stop, as the desktop recorded it before the core owned the log.
const (
	stopSource = "You"
	stopKind   = "hub.stop"
	// unconfirmed is the code of a stop that one owner did not confirm.
	unconfirmed = "OPERATION_OUTCOME_UNKNOWN"
)

// Stopping is the start of the core's own stop.
func Stopping(id, lifecycle string, at int64) Entry {
	var duration int64
	return Entry{
		ID:         id,
		At:         at,
		Source:     stopSource,
		Kind:       stopKind,
		Outcome:    "pending",
		DurationMs: &duration,
		Lifecycle: &Lifecycle{
			ID:    lifecycle,
			Phase: "started",
		},
	}
}

// Stopped is the end of the stop start began: done where every owner closed,
// unknown where one did not confirm.
func Stopped(start Entry, id string, at int64, confirmed bool) Entry {
	duration := max(0, at-start.At)
	entry := start
	entry.ID, entry.At, entry.DurationMs, entry.Outcome = id, at, &duration, "done"
	entry.Lifecycle = &Lifecycle{
		ID:    start.Lifecycle.ID,
		Phase: "observed",
	}
	if !confirmed {
		code := unconfirmed
		entry.Outcome, entry.Code = "unknown", &code
	}
	return entry
}
