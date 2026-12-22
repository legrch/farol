package registry

import "slices"

// Close removes a task and frees its place. An Agent that still owes a result
// holds it. An unknown outcome does not: the owner may close it, as today.
func (r Registry) Close(id string) (Registry, error) {
	i := r.find(id)
	if i < 0 {
		return r, ErrMissing
	}
	if r.entries[i].task.Agent.pending() {
		return r, ErrBusy
	}
	entries := slices.Delete(slices.Clone(r.entries), i, i+1)
	return r.advance(Registry{revision: r.revision + 1, entries: entries})
}
