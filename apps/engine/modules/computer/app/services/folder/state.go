package folder

import (
	"context"

	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

// state is what the saved document says, false where it cannot be shown.
func (s *Service) state(ctx context.Context) (settings.State, bool) {
	return settings.Shown(s.deps.Records.Current(ctx))
}

// running reports a connector that holds the approval.
func (s *Service) running(facts rules.Facts) bool {
	return facts.Connecting || s.deps.Connector.Running()
}

// verified is a folder usable now: the Computer step verified it at this
// generation and it carries the identity that verification bound. The code is
// empty where it is.
func (s *Service) verified(ctx context.Context, workspaceID string) (snapshot.Workspace, settings.State, string) {
	state, shown := s.state(ctx)
	if !shown {
		return snapshot.Workspace{}, state, rules.CodeNotFound
	}
	w, code := state.Usable(workspaceID)
	return w, state, code
}
