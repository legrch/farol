package folder

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// state is what the saved document says, false where it cannot be shown.
func (s *Service) state(ctx context.Context) (settings.State, bool) {
	current := s.deps.Records.Current(ctx)
	if current == nil {
		return settings.State{}, false
	}
	state, err := settings.Read(current)
	return state, err == nil
}

// running reports a connector that holds the approval.
func (s *Service) running(facts Facts) bool {
	return facts.Connecting || s.deps.Connector.Running()
}
