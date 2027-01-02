package execution

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// AdmitCatalogue admits the catalogue lease of an observation, after the same
// pre-admission step as every new admission. A refusal answers no lease.
func (c *Capability) AdmitCatalogue(ctx context.Context) (capabilityport.VerificationLease, error) {
	lease, err := c.admitCatalogue(ctx)
	if err != nil {
		return nil, err
	}
	return lease, nil
}
