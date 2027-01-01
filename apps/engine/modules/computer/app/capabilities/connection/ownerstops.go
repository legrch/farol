package connection

// OwnerStops counts the Disconnects of the owner.
func (s *Capability) OwnerStops() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ownerStops
}
