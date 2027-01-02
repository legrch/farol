package settings

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

func bound(generation uint64) State {
	named := authority.RootIdentity{
		Device: "1",
		Inode:  "2",
	}
	return State{
		Revision: 1,
		Computer: snapshot.Computer{
			ComputerID: "computer",
			Generation: 3,
			Commands:   authority.VerificationCommands,
			Workspaces: []snapshot.Workspace{{
				WorkspaceID:  "work",
				Root:         "/work",
				Access:       authority.ReadAccess,
				RootIdentity: &named,
				AccessCheck: &snapshot.AccessCheck{
					ComputerGeneration: generation,
					RootIdentity:       named,
				},
			}},
		},
		Step: snapshot.Readiness{Verified: &snapshot.Verification{
			ConfigRevision: generation,
			WorkspaceID:    new("work"),
		}},
	}
}

func TestAdvanceLeavesAnUnchangedApproval(t *testing.T) {
	before := bound(3)
	after := bound(3)
	after.Computer.Workspaces[0].AccessCheck.VerifiedAt = "later"
	if got := advance(before, after); got.Computer.Generation != 3 {
		t.Fatal("renewed evidence alone moved the generation")
	}
}

func TestAdvanceCarriesOnlyCurrentEvidence(t *testing.T) {
	for _, evidence := range []uint64{3, 2} {
		before := bound(evidence)
		after := bound(evidence)
		after.Computer.Workspaces[0].Access = authority.WriteAccess
		got := advance(before, after)
		want := evidence
		if evidence == 3 {
			want = 4
		}
		if got.Computer.Generation != 4 || got.Computer.Workspaces[0].AccessCheck.ComputerGeneration != want || got.Step.Verified.ConfigRevision != want {
			t.Fatalf("evidence of generation %d: %+v %+v", evidence, got.Computer, got.Step.Verified)
		}
		if after.Computer.Workspaces[0].AccessCheck.ComputerGeneration != evidence || after.Step.Verified.ConfigRevision != evidence {
			t.Fatal("the given state was changed")
		}
	}
}
