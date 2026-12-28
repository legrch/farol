package registry

// Restore takes the stored state into an empty registry, or refuses all of it.
// A turn that was running when the file was written has an unknown outcome, and
// so has an Agent that still owes a result. Reconciling any number of them is one
// revision step. The order is the file's.
func (r Registry) Restore(stored Stored) (Registry, error) {
	if r.revision != 0 || len(r.entries) != 0 {
		return r, ErrOccupied
	}
	if stored.Revision > maxInteger {
		return r, ErrRevision
	}
	if len(stored.Tasks) > Capacity {
		return r, ErrCapacity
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
		if task.Lifecycle == Running {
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
