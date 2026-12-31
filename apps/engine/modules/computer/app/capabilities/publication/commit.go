package publication

// Commit installs an admission under the same fence as a publication, and
// activates that fence when activate is set.
func (s *Capability) Commit(fence uint64, activate bool, install func()) error {
	return s.commit(fence, activate, install)
}
