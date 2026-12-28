package registry

// Drained reports whether the stored tasks owe no running work or agent result.
// The caller must validate the stored state before relying on this projection.
func (s Stored) Drained() bool {
	for _, task := range s.Tasks {
		if task.Lifecycle == Running || task.Lifecycle == Unknown || task.Agent.pending() {
			return false
		}
	}
	return true
}
