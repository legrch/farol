package authority

import (
	"context"

	authoritycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
)

var statuses = map[authoritycap.Status]string{
	authoritycap.Done:    "done",
	authoritycap.Refused: "refused",
	authoritycap.Unknown: "unknown",
}

func optional(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}

// shown is the document an answer carries. The command is over, so a request that
// ended meanwhile does not take its answer away.
func (s *Server) shown(ctx context.Context) (*computerv1.SettingsState, error) {
	return s.state(context.WithoutCancel(ctx))
}

// asked is one command as the desktop spells it. Whether it is one is its owner's to
// say, who answers that with the settings.
func asked(in *computerv1.AuthorityChange) authoritycap.ApplyCommand {
	out := authoritycap.ApplyCommand{Command: in.GetCommand()}
	if change := in.GetChange(); change != nil {
		out.Change = &authority.Change{
			Kind:              change.GetKind(),
			Now:               change.GetNow(),
			Revision:          change.Revision,
			CommandGeneration: change.CommandGeneration,
			Input:             []byte(change.GetInput()),
		}
	}
	if add := in.GetAdd(); add != nil {
		out.Add = &authority.Addition{
			SelectionID: add.GetSelectionId(),
			Access:      authority.Access(add.GetAccess()),
		}
		if picked := add.GetPicked(); picked != nil {
			out.Add.Picked = &authority.Picked{
				Answer: picked.GetAnswer(),
				Root:   picked.GetRoot(),
				Label:  picked.GetLabel(),
				Identity: authority.RootIdentity{
					Device: picked.GetIdentity().GetDevice(),
					Inode:  picked.GetIdentity().GetInode(),
				},
			}
		}
	}
	if verify := in.GetVerify(); verify != nil {
		out.Verify = &authority.Verification{
			WorkspaceID: verify.GetWorkspaceId(),
			CheckID:     verify.GetCheckId(),
			Runtime:     verify.GetRuntime(),
			Revision:    verify.ExpectedRevision,
		}
	}
	if codex := in.GetCodex(); codex != nil {
		out.Codex = &settings.CodexChoice{Path: codex.GetPath()}
		if expected := codex.GetExpected(); expected != nil {
			out.Codex.Expected = &settings.Codex{
				ExecutablePath:   expected.GetCanonicalPath(),
				ExecutableSHA256: expected.GetSha256(),
			}
		}
	}
	return out
}

// checked is what the check of a Codex came to, nil for a command that had none or
// that was refused before one.
func checked(result *authoritycap.ApplyResult) *computerv1.AuthorityCodexChecked {
	if result.Failed != "" {
		return &computerv1.AuthorityCodexChecked{Code: optional(string(result.Failed))}
	}
	found := result.Found
	if found == nil {
		return nil
	}
	has := found.Capabilities
	return &computerv1.AuthorityCodexChecked{Evidence: &computerv1.AuthorityCodexEvidence{
		Version:          found.Version,
		Protocol:         found.Protocol,
		ExecutableSha256: found.ExecutableSHA256,
		SchemaSha256:     found.SchemaSHA256,
		Capabilities: &computerv1.AuthorityCodexCapabilities{
			DynamicTools:          has.DynamicTools,
			CorrelatedToolCalls:   has.CorrelatedToolCalls,
			DescendantObservation: has.DescendantObservation,
			CollabObservation:     has.CollabObservation,
			Compaction:            has.Compaction,
		},
	}}
}
