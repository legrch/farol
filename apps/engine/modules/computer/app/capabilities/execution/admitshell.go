package execution

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// AdmitShell lends the same shell lease for correlation and process invocation.
// It joins no pre-admission step.
func (c *Capability) AdmitShell(ctx context.Context) (*Lease, error) {
	return c.admit(ctx, authority.Shell, false)
}
