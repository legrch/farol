package authority

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
)

var statuses = map[service.Status]string{service.Done: "done", service.Refused: "refused", service.Unknown: "unknown"}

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
func asked(in *computerv1.AuthorityChange) service.ApplyCommand {
	out := service.ApplyCommand{Command: in.GetCommand()}
	if change := in.GetChange(); change != nil {
		out.Change = &capability.AuthorityChange{Kind: change.GetKind(), Now: change.GetNow(), Revision: change.Revision, Input: []byte(change.GetInput())}
	}
	if add := in.GetAdd(); add != nil {
		out.Add = &capability.AuthorityAddition{SelectionID: add.GetSelectionId(), Access: authority.Access(add.GetAccess())}
		if picked := add.GetPicked(); picked != nil {
			out.Add.Picked = &capability.AuthorityPicked{Answer: picked.GetAnswer(), Root: picked.GetRoot(), Label: picked.GetLabel(),
				Identity: authority.RootIdentity{Device: picked.GetIdentity().GetDevice(), Inode: picked.GetIdentity().GetInode()}}
		}
	}
	if verify := in.GetVerify(); verify != nil {
		out.Verify = &capability.AuthorityVerification{WorkspaceID: verify.GetWorkspaceId(), CheckID: verify.GetCheckId(),
			Runtime: verify.GetRuntime(), Revision: verify.ExpectedRevision}
	}
	return out
}
