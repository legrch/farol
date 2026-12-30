package registry

// Cancellation is the result a surviving page could not deliver to its engine.
type Cancellation struct {
	TaskID, TurnID string
	Result         CancelResult
}

// Restore takes the stored state into an empty registry, or refuses all of it.
// A running turn without a matching cancellation has an unknown outcome, and
// so has an Agent that still owes a result. Reconciling any number of them is one
// revision step. The order is the file's.
func (r Registry) Restore(stored Stored, results ...Cancellation) (Registry, error) {
	if r.revision != 0 || len(r.entries) != 0 {
		return r, errOccupied
	}
	if stored.Revision > maxInteger {
		return r, ErrRevision
	}
	if len(stored.Tasks) > Capacity {
		return r, ErrCapacity
	}
	pending := make(map[string]Cancellation)
	for _, result := range results {
		if result.TaskID == "" || result.TurnID == "" || (result.Result != CancelConfirmed && result.Result != CancelUnknown) {
			return r, ErrValue
		}
		if _, duplicate := pending[result.TaskID]; duplicate {
			return r, ErrDuplicate
		}
		pending[result.TaskID] = result
	}
	next := Registry{revision: stored.Revision, entries: make([]entry, 0, len(stored.Tasks))}
	reconciled := false
	for _, task := range stored.Tasks {
		task, err := task.normalized()
		if err != nil {
			return r, err
		}
		if taken(next.entries, task) {
			return r, ErrDuplicate
		}
		// Settle only this admission, before a running turn becomes unknown.
		// A stored unknown or cancelled outcome is already final.
		result, found := pending[task.ID]
		if found && result.TurnID == task.TurnID && task.Lifecycle != Unknown && task.Lifecycle != Cancelled {
			task.Lifecycle = Lifecycle(result.Result)
			reconciled = true
		} else if task.Lifecycle == Running {
			task.Lifecycle = Unknown
			reconciled = true
		}
		if task.Agent.pending() {
			task.Agent = task.Agent.abandoned()
			reconciled = true
		}
		next.entries = append(next.entries, entry{task: task})
	}
	if reconciled {
		next.revision++
	}
	return r.advance(next)
}
