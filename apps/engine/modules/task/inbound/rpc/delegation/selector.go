package delegation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	profilesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
)

// Selector publishes addresses only on the surface of the same lifetime.
// A selection on another profile's surface would retain a client that this
// lifetime never closes.
type Selector struct {
	surface *Surface[capability.ProfileTurn]
}

func NewSelector(surface *Surface[capability.ProfileTurn], profile Profile[capability.ProfileTurn], lifetime *profilesvc.Service) (*Selector, error) {
	if surface == nil || surface.profile == nil || surface.profile != profile || lifetime == nil {
		return nil, profilesvc.Refuse("TASK_RUNTIME_OWNER_UNAVAILABLE")
	}
	return &Selector{surface: surface}, nil
}

// Handle returns the address published by the selected turn's surface.
func (s *Selector) Handle(ctx context.Context, turn capability.ProfileTurn, confirm func() error) (string, error) {
	handle, err := s.surface.selectTurn(ctx, turn, confirm)
	if err != nil {
		return "", err
	}
	return handle.HandleId, nil
}
