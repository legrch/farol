package execution

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Admit joins the pre-admission step and admits one lease of kind. A refusal
// answers no lease.
func (c *Capability) Admit(ctx context.Context, kind authority.Capability) (capability.Execution, error) {
	lease, err := c.admitJoined(ctx, kind)
	if err != nil {
		return nil, err
	}
	return lease, nil
}
