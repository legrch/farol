package delegation

import (
	"context"

	"github.com/legrch/farol/modules/task/app/port"
	profilesvc "github.com/legrch/farol/modules/task/app/services/profile"
	"github.com/legrch/farol/transport/desktop"
)

// NewSelector joins Task's selector to the surface its selections are addressed
// on. Both the surface and its lifetime must be composed.
func NewSelector(surface *Surface[port.ProfileTurn], lifetime *profilesvc.Service, gate port.ProfileGate) (*profilesvc.Selector, error) {
	if surface == nil || lifetime == nil {
		return nil, &Failure{"TASK_RUNTIME_OWNER_UNAVAILABLE"}
	}
	return profilesvc.NewSelector(lifetime, profilesvc.SelectorDependencies{
		Gate: gate, NewID: desktop.NewID, ValidID: desktop.ValidID,
		Surface: func(ctx context.Context, turn port.ProfileTurn) (string, error) {
			handle, err := surface.SelectCodex(ctx, turn)
			if err != nil {
				return "", err
			}
			return handle.HandleId, nil
		},
	})
}
