// Package claude narrows the owner's computer approval for the local Claude connector.
package claude

import (
	"slices"

	"github.com/legrch/farol/apps/engine/kernel/domain/uuid"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Grant holds the owner's choices, including folders that may have since been removed.
type Grant struct {
	Generation uint64
	Enabled    bool
	Folders    []Folder
	Commands   authority.Commands
}

type Folder struct {
	WorkspaceID string
	Access      authority.Access
}

func Default() Grant {
	return Grant{
		Generation: 1,
		Commands:   authority.NoCommands,
	}
}

func (g Grant) Valid() bool {
	if g.Generation == 0 || g.Generation > 1<<53-1 || len(g.Folders) > 64 ||
		g.Commands != authority.NoCommands && g.Commands != authority.WorkspaceCommands {
		return false
	}
	previous := ""
	for _, folder := range g.Folders {
		if !uuid.V4(folder.WorkspaceID) || folder.WorkspaceID <= previous ||
			folder.Access != authority.ReadAccess && folder.Access != authority.WriteAccess {
			return false
		}
		previous = folder.WorkspaceID
	}
	return true
}

// Same compares choices across generations.
func (g Grant) Same(other Grant) bool {
	return g.Enabled == other.Enabled && g.Commands == other.Commands && slices.Equal(g.Folders, other.Folders)
}
