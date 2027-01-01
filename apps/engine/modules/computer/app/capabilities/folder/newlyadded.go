package folder

// NewlyAdded identifies only the first follow-up of this exact addition.
func (s *Capability) NewlyAdded(id string, generation uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id == "" || id != s.addedID || generation != s.addedGeneration {
		return false
	}
	s.addedID = ""
	return true
}
