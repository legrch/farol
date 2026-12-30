package folder

import (
	"context"

	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

// verified is a folder usable now: the Computer step verified it at this
// generation and it carries the identity that verification bound. The code is
// empty where it is.
func (s *Service) verified(ctx context.Context, workspaceID string) (snapshot.Workspace, settings.State, string) {
	state, shown := s.state(ctx)
	w := state.Folder(workspaceID)
	if !shown || w == nil {
		return snapshot.Workspace{}, state, rules.CodeNotFound
	}
	if !state.Verified(workspaceID) || w.RootIdentity == nil {
		return snapshot.Workspace{}, state, rules.CodeUnverified
	}
	return *w, state, ""
}
