package registry

// Drained reports whether the stored tasks owe no running work.
// The caller must validate the stored state before relying on this projection.
func (s Stored) Drained() bool {
	for _, task := range s.Tasks {
		if task.Lifecycle == Running || task.Lifecycle == Unknown {
			return false
		}
	}
	return true
}
