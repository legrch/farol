package claim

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
func (c *Capability) Claim(_ context.Context, cmd ClaimCommand) (*ClaimResult, error) {
	if _, err := c.claim(cmd.OperationID, nil); err != nil {
		return nil, err
	}
	return &ClaimResult{}, nil
}

// AdmissionClaim binds the admission bar to the root's one claim set.
// A barred admission is a clean refusal. Other claim errors retain their
// original classification, since the ID may already have been used.
func AdmissionClaim(claims func() *Capability, barred func() bool) func(string) (bool, error) {
	if claims == nil || barred == nil {
		return nil
	}
	return func(id string) (bool, error) {
		return claims().claim(id, barred)
	}
}

func (c *Capability) claim(id string, barred func() bool) (bool, error) {
	c.gate.Lock()
	defer c.gate.Unlock()
	if barred != nil && barred() {
		return false, nil
	}
	if c.revoked() || !c.valid(id) || c.claimed.Claim(id) != nil {
		return false, c.unavailable()
	}
	return true, nil
}
