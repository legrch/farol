package resume

// Ended lets one start of the folder flow give the connector back, also one that
// this owner still meant to give back itself. Over a Stop of the owner it changes
// nothing.
func (s *Capability) Ended(live bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.endedBy != byOwner && (live || s.intends()) {
		s.endedBy = byChange
	}
}
