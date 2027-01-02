package settings

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Claude reads a checked document without saving a default for an absent grant.
func Claude(d *document.Object) claude.Grant {
	saved := d.At("connectors.claude")
	if saved == nil {
		return claude.Default()
	}
	grant := claude.Grant{Generation: saved.Count("generation"), Enabled: saved.Flag("enabled"), Commands: authority.Commands(saved.Text("commands"))}
	for _, item := range saved.List("folders") {
		folder := item.(*document.Object)
		grant.Folders = append(grant.Folders, claude.Folder{WorkspaceID: folder.Text("workspaceId"), Access: authority.Access(folder.Text("access"))})
	}
	return grant
}
