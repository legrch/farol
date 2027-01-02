package authority

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Identify is the folders' owner's own measurement of a root.
func (s *Capability) Identify(ctx context.Context, root string) (*capabilityport.IdentifyResult, error) {
	return s.deps.Folders.Identify(ctx, root)
}
