package publication

import "context"

// AttachRenewalCommand makes the bound renewal of one started slot the attached
// one. Attached runs under R after the swap, for the slot's own record of it.
type AttachRenewalCommand struct {
	Attached func()
}

// AttachRenewalResult reports the attachment.
type AttachRenewalResult struct{}

// AttachRenewal replaces the attached renewal with the bound one under R; a nil
// bound renewal detaches.
func (r renewing) AttachRenewal(_ context.Context, cmd AttachRenewalCommand) (*AttachRenewalResult, error) {
	s := r.s
	s.state.Lock()
	defer s.state.Unlock()
	s.renewal = r.renewal
	if cmd.Attached != nil {
		cmd.Attached()
	}
	return &AttachRenewalResult{}, nil
}

// detachRenewal detaches one slot's renewal. attached reads the slot's record
// of it under R, and the attached renewal is cleared only when it is still the
// slot's own; a later slot's renewal stays attached.
func (s *Service) detachRenewal(attached func() *Renewal) error {
	if attached == nil {
		return s.unavailable()
	}
	s.state.Lock()
	defer s.state.Unlock()
	if s.renewal == attached() {
		s.renewal = nil
	}
	return nil
}
