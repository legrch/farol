package folder

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Approvals are the two folder commands that the owner of the authority has made
// under its own admission.
type Approvals struct{ Folders *Service }

var _ capability.AuthorityFolders = Approvals{}

// Add approves the picked folder.
func (a Approvals) Add(ctx context.Context, facts capability.AuthorityFacts, asked capability.AuthorityAddition) (capability.AuthorityAdded, error) {
	command := AddCommand{Facts: Facts(facts), SelectionID: asked.SelectionID, Access: asked.Access}
	if picked := asked.Picked; picked != nil {
		command.Picked = &Picked{Answer: PickAnswer(picked.Answer), Root: picked.Root, Label: picked.Label, Identity: picked.Identity}
	}
	result, err := a.Folders.Add(ctx, command)
	if err != nil {
		return capability.AuthorityAdded{}, err
	}
	return capability.AuthorityAdded{Recorded: capability.Recorded{Status: result.Status, Code: result.Code}, WorkspaceID: result.WorkspaceID}, nil
}

// Verify verifies one folder.
func (a Approvals) Verify(ctx context.Context, facts capability.AuthorityFacts, asked capability.AuthorityVerification) (capability.AuthorityVerified, error) {
	result, err := a.Folders.Verify(ctx, VerifyCommand{Facts: Facts(facts), WorkspaceID: asked.WorkspaceID, CheckID: asked.CheckID,
		ExpectedRevision: asked.Revision, Runtime: asked.Runtime})
	if err != nil {
		return capability.AuthorityVerified{}, err
	}
	return capability.AuthorityVerified{Recorded: capability.Recorded{Status: result.Status, Code: result.Code},
		WritableByOthers: result.WritableByOthers, Drift: result.Drift}, nil
}
