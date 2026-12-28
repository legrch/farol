package root

import (
	"slices"

	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/profile"
)

// Composable refuses a root composition without an identified owner, Computer
// and backend context, or without one of its concrete parts.
func Composable(backend wire.Context, ownerID, computerID string, present ...bool) error {
	identified := profile.ValidID(ownerID) && profile.ValidID(computerID) && profile.ValidID(backend.ProfileId) && profile.ValidID(backend.BackendGeneration)
	if slices.Contains(present, false) || !identified {
		return workspacect.StoreUnavailable()
	}
	return nil
}
