package authority

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Identify is the folders' owner's own measurement of a root.
func (s *Capability) Identify(ctx context.Context, root string) (authority.RootIdentity, bool, error) {
	return s.deps.Folders.Identify(ctx, root)
}
