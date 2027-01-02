package slot

// Claim takes the slot alone, without waiting. Its release frees this claim,
// once.
func (s *Capability) Claim() func() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy() {
		return nil
	}
	s.alone = true
	return s.once(func() { s.alone = false })
}
