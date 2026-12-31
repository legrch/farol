package publication

// Retiring is the root's retirement; the caller holds the effects gate.
func (s *Capability) Retiring() bool { return s.retiring }
