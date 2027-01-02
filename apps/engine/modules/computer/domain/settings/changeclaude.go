package settings

import (
	"cmp"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// ChangeClaude checks the owner's choices against the folders at the time of the write.
func ChangeClaude(choice claude.Grant) Change {
	choice.Folders = slices.Clone(choice.Folders)
	slices.SortFunc(choice.Folders, func(a, b claude.Folder) int {
		return cmp.Compare(a.WorkspaceID, b.WorkspaceID)
	})
	return func(before *document.Object) (*document.Object, error) {
		saved := Claude(before)
		next := choice
		next.Generation = saved.Generation
		if !next.Valid() {
			return nil, domain.ErrSettingsInput
		}
		if next.Enabled && len(next.Folders) == 0 {
			return nil, domain.ErrClaudeFolderRequired
		}
		allowed := limited(next, before.List("computer.workspaces"))
		if next.Enabled && !allowed.Same(next) {
			return nil, domain.ErrClaudeFolderNotApproved
		}
		if saved.Same(allowed) {
			return before, nil
		}
		if before.Count("revision") >= lastRevision {
			return nil, domain.ErrSettingsInput
		}
		return saveClaude(bumped(before), allowed)
	}
}

// limited keeps the requested access within Computer's approval. Disabling
// remains possible even when the owner sends an older list of folders.
func limited(grant claude.Grant, workspaces []any) claude.Grant {
	folders := make([]claude.Folder, 0, len(grant.Folders))
	for _, folder := range grant.Folders {
		workspace, _ := folderAt(workspaces, folder.WorkspaceID)
		if workspace == nil {
			continue
		}
		if workspace.Text("access") != string(authority.WriteAccess) {
			folder.Access = authority.ReadAccess
		}
		folders = append(folders, folder)
	}
	grant.Folders = folders
	return grant
}
