package authority

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// Resumes is the folder check as the automatic resume asks for it: the owner's
// ordinary command, admitted by the authority's owner as every command that
// rebinds the authority is, and made by the folders' owner.
type Resumes struct {
	Authority *Service
	// Slot is the connector's one operation.
	Slot capability.StartSlot
	// Runtime names the desktop's runtime; empty is an offline one, as is none.
	Runtime func() string
}

var _ capability.ResumeFolders = Resumes{}

// Identify is the folders' owner's own measurement of a root.
func (r Resumes) Identify(ctx context.Context, root string) (authority.RootIdentity, bool, error) {
	return r.Authority.deps.Folders.Identify(ctx, root)
}

// Verify runs one check of one folder to its end. Once admitted it is finished
// whatever becomes of ctx.
func (r Resumes) Verify(ctx context.Context, verification capability.ResumeVerification) capability.ResumeAnswer {
	deps := r.Authority.deps
	// A desktop that quits admits no command.
	if deps.Desktop.Facts().Closed {
		return capability.ResumeAnswer{Status: Refused, Code: codeTransition}
	}
	// The kind alone says what the command is to the authority.
	unread := false
	writer := Writer{Authority: r.Authority,
		Apply: func(ctx context.Context) (connector.Recorded, error) {
			facts, runtime := deps.Desktop.Facts(), ""
			if r.Runtime != nil {
				runtime = r.Runtime()
			}
			checked, err := deps.Folders.Verify(ctx, rules.Facts{Connecting: r.Slot.Busy(),
				Closed: facts.Closed, Editing: facts.Editing}, authority.Verification{
				WorkspaceID: verification.WorkspaceID, Revision: verification.Revision,
				Confirms: verification.Confirms, Runtime: runtime,
			})
			if err != nil {
				return connector.Recorded{}, err
			}
			unread = checked.Unread
			return connector.Recorded{Status: checked.Status, Code: checked.Code}, nil
		},
	}
	result, err := writer.Change(ctx, ChangeCommand{Command: document.New(document.Pair{Key: "kind", Value: "computer.verify-workspace"})})
	if err != nil {
		// Both owners answer every outcome as a result: no answer says nothing
		// about the check.
		return capability.ResumeAnswer{Status: Unknown, Code: codeWrite}
	}
	return capability.ResumeAnswer{Status: result.Status, Code: result.Code, Unread: unread}
}
