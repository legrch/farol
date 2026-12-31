package folder

// Hangs reports a read of root that was left to run.
func (s *Capability) Hangs(root string) bool {
	s.mu.lock()
	defer s.mu.unlock()
	return s.hangs(root)
}
