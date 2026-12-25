package settings

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// A folder check, a reload and a binding keep an unknown file effect.
func TestEvidenceKeepsAnUnknownFileEffect(t *testing.T) {
	state := bound(3)
	state.Step.OutcomeUnknown = true
	check, err := Check(state, CheckCommand{WorkspaceID: "work", ExpectedGeneration: 3, Success: true, RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}, At: "later"})
	if err != nil || check.Step.OutcomeUnknown != nil {
		t.Fatal(check.Step, err)
	}
	if d := settle(state, state); d.Step.OutcomeUnknown != nil {
		t.Fatal(d.Step)
	}
	state.Computer.Workspaces[0].RootIdentity = nil
	bind, err := Bind(state, BindCommand{WorkspaceID: "work", ExpectedRevision: 1, ExpectedRoot: "/work", RootIdentity: authority.RootIdentity{Device: "7", Inode: "8"}})
	if err != nil || bind.Step.OutcomeUnknown != nil {
		t.Fatal(bind.Step, err)
	}
}

// A check that began before the mark of an unknown file effect says nothing about
// that effect; one that began under the mark ends it.
func TestVerifyEndsNoMarkMadeDuringIt(t *testing.T) {
	state := bound(3)
	cmd := VerifyCommand{WorkspaceID: "work", RootIdentity: *state.Computer.Workspaces[0].RootIdentity, Unmarked: true}
	if _, err := Verify(state, cmd); err != nil {
		t.Fatal(err)
	}
	state.Step.OutcomeUnknown = true
	if _, err := Verify(state, cmd); err != CheckOutdated {
		t.Fatal(err)
	}
	cmd.Unmarked = false
	if d, err := Verify(state, cmd); err != nil || d.Step.OutcomeUnknown == nil || *d.Step.OutcomeUnknown {
		t.Fatal(d.Step, err)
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
