package slot

// Stop lets no hold that lasts between calls begin, until its release, once. It holds
// nothing: what has the slot goes on, and EndChecks ends the checks.
func (s *Capability) Stop() (release func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stops++
	return s.once(func() { s.stops-- })
}
