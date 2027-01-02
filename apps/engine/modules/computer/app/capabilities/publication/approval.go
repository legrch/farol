package publication

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// Approval takes the Settings lease of the requested publication. It asks for a
// native workspace when it is called, including after a withdrawal: without one
// it refuses before it judges the publication.
func (s *Capability) Approval(ctx context.Context, requested identity.Publication) (capabilityport.CurrentOwnerApproval, error) {
	if !s.native.HasNative() {
		return nil, workspace.Unavailable()
	}
	return s.Lease(ctx, requested)
}
