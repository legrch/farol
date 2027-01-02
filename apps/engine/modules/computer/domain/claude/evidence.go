package claude

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

// Sandboxed lists the folders with current proof for restricted commands.
func Sandboxed(computer snapshot.Computer, readiness snapshot.Readiness) map[string]bool {
	proven := make(map[string]bool)
	if computer.FilePolicy != authority.RootScopedFiles {
		return proven
	}
	for _, workspace := range computer.Workspaces {
		if approval.FolderProven(computer, readiness, workspace) {
			proven[workspace.WorkspaceID] = true
		}
	}
	return proven
}
