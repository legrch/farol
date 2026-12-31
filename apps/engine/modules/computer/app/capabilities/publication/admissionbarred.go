package publication

// AdmissionBarred mirrors Withdrawing for the claim set, which reads it under
// the root state gate and must never take the fence gate.
func (s *Capability) AdmissionBarred() bool { return s.admissionBarred }
