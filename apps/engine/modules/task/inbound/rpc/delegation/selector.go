package delegation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	profilesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	"github.com/legrch/farol/pkg/envelope"
)

// NewSelector joins Task's selector to the surface its selections are addressed
// on. Both must be composed over the one profile that holds the lifetime: a
// selection published in another profile's surface would keep a client there that
// this lifetime never closes.
func NewSelector(surface *Surface[capability.ProfileTurn], profile Profile[capability.ProfileTurn], lifetime *profilesvc.Service, gate client.ProfileGate) (*profilesvc.Selector, error) {
	if surface == nil || surface.profile == nil || surface.profile != profile || lifetime == nil {
		return nil, profilesvc.Refuse("TASK_RUNTIME_OWNER_UNAVAILABLE")
	}
	return profilesvc.NewSelector(lifetime, profilesvc.SelectorDependencies{
		Gate: gate, NewID: envelope.NewID, ValidID: envelope.ValidID,
		Surface: func(ctx context.Context, turn capability.ProfileTurn) (string, error) {
			handle, err := surface.SelectCodex(ctx, turn)
			if err != nil {
				return "", err
			}
			return handle.HandleId, nil
		},
	})
}
