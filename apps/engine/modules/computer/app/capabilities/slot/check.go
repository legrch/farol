package slot

// Check takes the slot for one call of a check, beside other checks and without
// waiting. Its release ends this call's claim, once.
func (s *Capability) Check() func() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.alone {
		return nil
	}
	s.steps++
	return s.once(func() { s.steps-- })
}
