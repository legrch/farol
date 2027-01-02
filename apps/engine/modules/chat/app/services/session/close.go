package session

import "context"

// CloseCommand reports a request the adapter could not admit: it is refused
// under the same gate and claims nothing.
type CloseCommand struct {
	Malformed bool
}

type CloseResult struct{}

// Close drains the session once. The claim is verified before the first step
// and again after the last, so a claim lost meanwhile is never reported drained.
func (s *Service) Close(ctx context.Context, cmd CloseCommand) (*CloseResult, error) {
	d := s.deps
	d.Gate.Lock()
	defer d.Gate.Unlock()
	if s.attempted || cmd.Malformed {
		return nil, Refused
	}
	s.attempted = true
	if d.Claim.Verify() != nil || d.Drain(ctx) != nil || d.Claim.Verify() != nil {
		return nil, Unconfirmed
	}
	return &CloseResult{}, nil
}

type Code string

func (c Code) Error() string {
	return string(c)
}

const (
	Refused     Code = "FRESH_SESSION_CLOSE_REFUSED"
	Unconfirmed Code = "FRESH_SESSION_DRAIN_UNCONFIRMED"
)
