package connection

// ConfirmedStops is the count of the last confirmed Disconnect.
func (s *Capability) ConfirmedStops() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.confirmedStops
}
