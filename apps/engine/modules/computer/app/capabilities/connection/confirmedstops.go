package connection

// ConfirmedStops is the count of the last confirmed Disconnect.
func (s *Capability) ConfirmedStops() uint64 {
	s.mu.lock()
	defer s.mu.unlock()
	return s.confirmedStops
}
