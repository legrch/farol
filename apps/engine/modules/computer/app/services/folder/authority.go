package folder

import (
	"context"

	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Approvals are the folder commands that the owner of the authority has made
// under its own admission, and the measurement the resume asks it for.
type Approvals struct{ Folders *Service }

var _ capability.AuthorityFolders = Approvals{}

// Add approves the picked folder.
func (a Approvals) Add(ctx context.Context, facts capability.AuthorityFacts, asked authority.Addition) (capability.AuthorityAdded, error) {
	command := AddCommand{Facts: rules.Facts(facts), SelectionID: asked.SelectionID, Access: asked.Access}
	if picked := asked.Picked; picked != nil {
		command.Picked = &rules.Picked{Answer: rules.PickAnswer(picked.Answer), Root: picked.Root, Label: picked.Label, Identity: picked.Identity}
	}
	result, err := a.Folders.Add(ctx, command)
	if err != nil {
		return capability.AuthorityAdded{}, err
	}
	return capability.AuthorityAdded{Recorded: connector.Recorded{Status: result.Status, Code: result.Code}, WorkspaceID: result.WorkspaceID, Revision: result.Revision}, nil
}

// Verify verifies one folder.
func (a Approvals) Verify(ctx context.Context, facts capability.AuthorityFacts, asked authority.Verification) (connector.AuthorityVerified, error) {
	result, err := a.Folders.Verify(ctx, VerifyCommand{Facts: rules.Facts(facts), WorkspaceID: asked.WorkspaceID, CheckID: asked.CheckID,
		ExpectedRevision: asked.Revision, Generation: asked.Generation, Runtime: asked.Runtime, Confirms: asked.Confirms})
	if err != nil {
		return connector.AuthorityVerified{}, err
	}
	return connector.AuthorityVerified{Recorded: connector.Recorded{Status: result.Status, Code: result.Code},
		Binding: result.Binding, WritableByOthers: result.WritableByOthers, Drift: result.Drift, Unread: result.Unread}, nil
}

// Identify is the folders' owner's own measurement of a root.
func (a Approvals) Identify(ctx context.Context, root string) (identity authority.RootIdentity, unread bool, err error) {
	found, err := a.Folders.Identify(ctx, IdentifyQuery{Root: root})
	if err != nil {
		return identity, false, err
	}
	return found.Identity, found.Unread, nil
}
