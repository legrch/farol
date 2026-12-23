package settings

import (
	"testing"

	"github.com/legrch/farol/modules/computer/domain/authority"
)

// Only the owner's verification or a new owner choice ends an unknown file
// effect; refreshed evidence does not.
func TestEvidenceKeepsAnUnknownFileEffect(t *testing.T) {
	state := bound(3)
	state.Step.OutcomeUnknown = true
	check, err := Check(state, CheckCommand{WorkspaceID: "work", ExpectedGeneration: 3, Success: true, RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}, At: "later"})
	if err != nil || check.Step.OutcomeUnknown != nil {
		t.Fatal(check.Step, err)
	}
	if d := Load(state); d.Step.OutcomeUnknown != nil {
		t.Fatal(d.Step)
	}
	state.Computer.Workspaces[0].RootIdentity = nil
	bind, err := Bind(state, BindCommand{WorkspaceID: "work", ExpectedRevision: 1, ExpectedRoot: "/work", RootIdentity: authority.RootIdentity{Device: "7", Inode: "8"}})
	if err != nil || bind.Step.OutcomeUnknown != nil {
		t.Fatal(bind.Step, err)
	}
}

func TestVerifyKeepsItsOwnEvidence(t *testing.T) {
	state := bound(3)
	state.Computer.Workspaces[0].RootIdentity = nil
	measured := authority.GitMetadata{GitDirectory: "/elsewhere/.git", CommonDirectory: "/elsewhere/.git"}
	cmd := VerifyCommand{WorkspaceID: "work", RootIdentity: authority.RootIdentity{Device: "7", Inode: "8"}, GitMetadata: &Next[authority.GitMetadata]{Value: &measured}}
	d, err := Verify(state, cmd)
	if err != nil {
		t.Fatal(err)
	}
	measured.GitDirectory = "/changed"
	cmd.GitMetadata.Value = nil
	cmd.RootIdentity.Inode = "9"
	folder := d.Folders[0]
	if folder.GitMetadata.Value == nil || folder.GitMetadata.Value.GitDirectory != "/elsewhere/.git" || folder.RootIdentity.Inode != "8" || folder.AccessCheck.Value.RootIdentity.Inode != "8" {
		t.Fatalf("the answer aliases the caller's evidence: %+v", folder)
	}
}
