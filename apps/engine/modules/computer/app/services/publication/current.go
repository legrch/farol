package publication

// Current is the root state one currentness check reads: the fence, the
// uncertainty and a copy of the record.
type Current struct {
	Revision          uint64
	Active, Exhausted bool
	// Withdrawing is a withdrawal under way: nothing is current beside it.
	Withdrawing bool
	Unknown     bool
	Known       *Known
}

// Fence is the fence the record was published at, and whether there is one.
func (k *Known) Fence() (string, bool) {
	if k == nil {
		return "", false
	}
	return k.Publication.Fence, true
}

// revoked is read by the claim set with the State gate held.
func (s *Service) revoked() bool { return s.unknown }

// knownCopy copies the record with its own published and renewed approvals,
// so no reader can change the root state; the caller holds R. Task stays
// shared: it is opaque here, and Amend replaces the value without changing it.
func (s *Service) knownCopy() *Known {
	if s.known == nil {
		return nil
	}
	out := *s.known
	out.Approval = s.known.Approval.Clone()
	if s.known.Current != nil {
		current := s.known.Current.Clone()
		out.Current = &current
	}
	return &out
}
