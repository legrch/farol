package slot

// Claim takes the slot alone, without waiting. Its release frees this claim,
// once.
func (s *Capability) Claim() (release func(), ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy() {
		return nil, false
	}
	s.alone = true
	return s.once(func() { s.alone = false }), true
}
