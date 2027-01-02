package request

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// claudeChoice also checks callers of Decide that supplied a parsed object.
// Only the writer assigns the generation.
func claudeChoice(input *document.Object) (settings.Change, error) {
	checked, err := document.Input("claude", input)
	if err != nil {
		return nil, domain.ErrPolicyInput
	}
	grant := claude.Grant{
		Enabled:  checked.Flag("enabled"),
		Commands: authority.Commands(checked.Text("commands")),
	}
	for _, member := range checked.List("folders") {
		folder := member.(*document.Object)
		grant.Folders = append(grant.Folders, claude.Folder{
			WorkspaceID: folder.Text("workspaceId"),
			Access:      authority.Access(folder.Text("access")),
		})
	}
	return settings.ChangeClaude(grant), nil
}
