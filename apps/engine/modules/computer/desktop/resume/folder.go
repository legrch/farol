package resume

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	authorityapp "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	folder "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Folders is the folder check as the resume asks for it: the owner's ordinary
// command, admitted by the authority's owner as every command that rebinds the
// authority is, and made by the folders' owner.
type Folders struct {
	Authority *authorityapp.Service
	Folders   *folder.Service
	Desktop   capability.ResumeDesktop
	// Slot is the connector's one operation.
	Slot capability.ResumeHold
	// Runtime names the desktop's runtime; empty is an offline one, as is none.
	Runtime func() string
}

var _ capability.ResumeFolders = Folders{}

// Identify is the folders' owner's own measurement of a root.
func (f Folders) Identify(ctx context.Context, root string) (identity authority.RootIdentity, unread bool, err error) {
	found, err := f.Folders.Identify(ctx, folder.IdentifyQuery{Root: root})
	if err != nil {
		return identity, false, err
	}
	return found.Identity, found.Unread, nil
}

// Verify runs one check of one folder to its end. Once admitted it is finished
// whatever becomes of ctx.
func (f Folders) Verify(ctx context.Context, verification capability.ResumeVerification) capability.ResumeAnswer {
	// A desktop that quits admits no command.
	if f.Desktop.Facts().Closed {
		return capability.ResumeAnswer{Status: capability.RecordRefused, Code: "AUTHORITY_CHANGE_IN_PROGRESS"}
	}
	// The kind alone says what the command is to the authority.
	unread := false
	result, err := f.Authority.Change(ctx, authorityapp.ChangeCommand{
		Command: document.New(document.Pair{Key: "kind", Value: "computer.verify-workspace"}),
		Apply: func(ctx context.Context) (capability.Recorded, error) {
			facts, runtime := f.Desktop.Facts(), ""
			if f.Runtime != nil {
				runtime = f.Runtime()
			}
			checked, err := f.Folders.Verify(ctx, folder.VerifyCommand{
				Facts: folder.Facts{Agent: facts.Agent, Connecting: f.Slot.Held(),
					Closed: facts.Closed, Editing: facts.Editing},
				WorkspaceID: verification.WorkspaceID, ExpectedRevision: verification.Revision,
				Confirms: verification.Confirms, Runtime: runtime,
			})
			if err != nil {
				return capability.Recorded{}, err
			}
			unread = checked.Unread
			return capability.Recorded{Status: checked.Status, Code: checked.Code}, nil
		},
	})
	if err != nil {
		// Both owners answer every outcome as a result: no answer says nothing
		// about the check.
		return capability.ResumeAnswer{Status: capability.RecordUnknown, Code: "SETTINGS_WRITE_FAILED"}
	}
	return capability.ResumeAnswer{Status: result.Status, Code: result.Code, Unread: unread}
}
