package publication

// Unknown is the root's uncertainty; the caller holds the root state gate.
func (s *Capability) Unknown() bool { return s.unknown }
