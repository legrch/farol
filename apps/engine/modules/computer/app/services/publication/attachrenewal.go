package publication

import "context"

// AttachRenewalCommand makes the bound renewal of one started slot the attached
// one and records the swap on that slot under the same gate.
type AttachRenewalCommand struct{}

// AttachRenewalResult reports the attachment.
type AttachRenewalResult struct{}

// AttachRenewal replaces the attached renewal with the bound one under R; a nil
// bound renewal detaches.
func (r renewing) AttachRenewal(_ context.Context, _ AttachRenewalCommand) (*AttachRenewalResult, error) {
	s := r.s
	s.state.Lock()
	defer s.state.Unlock()
	s.renewal = r.renewal
	if r.slot != nil {
		r.slot.Renewal = r.renewal
	}
	return &AttachRenewalResult{}, nil
}

// A closing slot cannot detach the renewal of a later slot.
func (s *Service) detachRenewal(slot *Renewals) {
	s.state.Lock()
	defer s.state.Unlock()
	if s.renewal == slot.Renewal {
		s.renewal = nil
	}
}
