package claim

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

func (c *Capability) claim(id string, barred capabilityport.Verification) (bool, error) {
	c.gate.Lock()
	defer c.gate.Unlock()
	if barred != nil && barred.AdmissionBarred() {
		return false, nil
	}
	if c.revoked.Unknown() || !identity.OperationID(id) || c.claimed.Claim(id) != nil {
		return false, workspace.Unavailable()
	}
	return true, nil
}

// Claim shares the operation set with all ledger views.
func (c *Capability) Claim(_ context.Context, operationID string) error {
	return c.Consume(operationID)
}
