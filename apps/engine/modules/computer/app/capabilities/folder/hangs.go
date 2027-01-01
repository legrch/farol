package folder

// Hangs reports a read of root that was left to run.
func (s *Capability) Hangs(root string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hangs(root)
}
