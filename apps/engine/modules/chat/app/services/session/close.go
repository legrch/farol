package session

import "context"

// CloseSessionCommand reports a request the adapter could not admit: it is refused
// under the same gate and claims nothing.
type CloseSessionCommand struct {
	Malformed bool
}

// CloseSession drains the session once. The claim is verified before the first step
// and again after the last, so a claim lost meanwhile is never reported drained.
func (s *Service) CloseSession(ctx context.Context, cmd CloseSessionCommand) error {
	d := s.deps
	d.Gate.Lock()
	defer d.Gate.Unlock()
	if s.attempted || cmd.Malformed {
		return Refused
	}
	s.attempted = true
	if d.Claim.Verify() != nil || d.Drain.Session(ctx) != nil || d.Claim.Verify() != nil {
		return Unconfirmed
	}
	return nil
}

type Code string

func (c Code) Error() string {
	return string(c)
}

const (
	Refused     Code = "FRESH_SESSION_CLOSE_REFUSED"
	Unconfirmed Code = "FRESH_SESSION_DRAIN_UNCONFIRMED"
)
