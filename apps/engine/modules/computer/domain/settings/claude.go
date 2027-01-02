package settings

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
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
	grant := claude.Grant{
		Generation: saved.Count("generation"),
		Enabled:    saved.Flag("enabled"),
		Commands:   authority.Commands(saved.Text("commands")),
	}
	for _, item := range saved.List("folders") {
		folder := item.(*document.Object)
		grant.Folders = append(grant.Folders, claude.Folder{
			WorkspaceID: folder.Text("workspaceId"),
			Access:      authority.Access(folder.Text("access")),
		})
	}
	return grant
}

// saveClaude shares the revision of the change that caused the new grant.
func saveClaude(d *document.Object, grant claude.Grant) (*document.Object, error) {
	grant.Generation++
	if !grant.Valid() || d.Count("revision") > lastRevision {
		return nil, domain.ErrSettingsInput
	}
	folders := make([]any, len(grant.Folders))
	for i, folder := range grant.Folders {
		folders[i] = document.New(kv("workspaceId", folder.WorkspaceID), kv("access", string(folder.Access)))
	}
	saved := document.New(
		kv("generation", float64(grant.Generation)),
		kv("enabled", grant.Enabled),
		kv("folders", folders),
		kv("commands", string(grant.Commands)),
	)
	return d.With("connectors.claude", saved), nil
}
