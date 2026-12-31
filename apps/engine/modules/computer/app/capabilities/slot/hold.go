package slot

// Hold takes the slot as Check does, for a check that lasts between its calls.
// A Stop under way refuses it. ended is called where EndChecks ended the hold, after which its release does
// nothing.
func (s *Capability) Hold(ended func()) (release func(), ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.alone || s.stops > 0 {
		return nil, false
	}
	if s.holds == nil {
		s.holds = map[*lasting]struct{}{}
	}
	hold := &lasting{ended: ended}
	s.holds[hold] = struct{}{}
	return s.once(func() { delete(s.holds, hold) }), true
}
