package connection

// OwnerStops counts the Disconnects of the owner.
func (s *Capability) OwnerStops() uint64 {
	s.mu.lock()
	defer s.mu.unlock()
	return s.ownerStops
}
