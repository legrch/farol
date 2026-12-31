package task

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// Admit says whether a preview of this kind may be made under the facts. A
// read-only one names its workspace.
func Admit(kind operation.Kind, workspace string, facts Facts) error {
	settings := facts.Settings
	switch {
	case settings == nil:
		return domain.ErrSettings
	case settings.ReviewRequired:
		return domain.ErrTaskReview
	case settings.Account == "":
		return domain.ErrAccountUnverified
	case kind != operation.Readonly:
		return nil
	case !settings.verified(workspace):
		return domain.ErrWorkspaceMissing
	}
	if held, _ := settings.workspace(workspace); !held.Identified {
		return domain.ErrWorkspaceUnidentified
	}
	return nil
}
