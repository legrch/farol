package resume

// Answered looks again after a command, which may have left a file mark or
// ended one. It does not wait, and before the launch it does nothing: the
// launch looks itself.
func (s *Capability) Answered() {
	s.observe()
}
