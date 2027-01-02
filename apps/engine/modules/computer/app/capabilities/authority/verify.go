package authority

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// Verify runs one check of one folder to its end. Once admitted it is finished
// whatever becomes of ctx.
func (s *Capability) Verify(ctx context.Context, verification capabilityport.ResumeVerification) capabilityport.ResumeAnswer {
	deps := s.deps
	// A desktop that quits admits no command.
	if deps.Desktop.Facts().Closed {
		return capabilityport.ResumeAnswer{
			Status: Refused,
			Code:   codeTransition,
		}
	}
	// The kind alone says what the command is to the authority.
	unread := false
	writer := Writer{Authority: s,
		Apply: func(ctx context.Context) (connector.Recorded, error) {
			facts, runtime := deps.Desktop.Facts(), ""
			if deps.Runtime != nil {
				runtime = deps.Runtime.Facts().Runtime()
			}
			checked, err := deps.Folders.Verify(ctx, capabilityport.FolderVerifyParams{
				Facts: folder.Facts{Connecting: deps.Slot.Busy(),
					Closed: facts.Closed},
				Verification: authority.Verification{
					WorkspaceID: verification.WorkspaceID,
					Revision:    verification.Revision,
					Confirms:    verification.Confirms,
					Runtime:     runtime,
				},
			})
			if err != nil {
				return connector.Recorded{}, err
			}
			unread = checked.Unread
			return connector.Recorded{
				Status: checked.Status,
				Code:   checked.Code,
			}, nil
		},
	}
	result, err := writer.Change(ctx, ChangeCommand{Command: document.New(document.Pair{
		Key:   "kind",
		Value: "computer.verify-workspace",
	})})
	if err != nil {
		// Both owners answer every outcome as a result: no answer says nothing
		// about the check.
		return capabilityport.ResumeAnswer{
			Status: Unknown,
			Code:   codeWrite,
		}
	}
	return capabilityport.ResumeAnswer{
		Status: result.Status,
		Code:   result.Code,
		Unread: unread,
	}
}
