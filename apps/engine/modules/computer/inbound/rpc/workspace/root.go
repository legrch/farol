package workspace

import (
	"slices"

	workspacedomain "github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/profile"
)

// Composable refuses a root composition without an identified owner, Computer
// and backend context, or without one of its concrete parts.
func Composable(backend wire.Context, ownerID, computerID string, present ...bool) error {
	identified := profile.ValidID(ownerID) && profile.ValidID(computerID) && profile.ValidID(backend.ProfileId) && profile.ValidID(backend.BackendGeneration)
	if slices.Contains(present, false) || !identified {
		return workspacedomain.Unavailable()
	}
	return nil
}

// Peer projects only the public desktop context from an identity.
func Peer(profileID, generation string) wire.Context {
	return wire.Context{ProfileId: profileID, BackendGeneration: generation}
}
