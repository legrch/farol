package operation

import "context"

// ClaimCommand consumes one operation ID.
type ClaimCommand struct {
	OperationID string
}

// ClaimResult reports a fresh claim.
type ClaimResult struct{}

// Claim consumes the ID for this lifetime. After a revocation, for an invalid
// ID and for any ID claimed before, whatever its outcome, it refuses with the
// one refusal and changes nothing. The context is not consulted: a claim
// never waits and is decided by the claim set alone.
func (s *Service) Claim(_ context.Context, cmd ClaimCommand) (*ClaimResult, error) {
	s.gate.Lock()
	defer s.gate.Unlock()
	if s.revoked() || !s.valid(cmd.OperationID) || s.claimed.Claim(cmd.OperationID) != nil {
		return nil, s.unavailable()
	}
	return &ClaimResult{}, nil
}
