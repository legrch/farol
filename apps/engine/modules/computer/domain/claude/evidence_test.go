package claude

import (
	"maps"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

func TestSandboxed(t *testing.T) {
	root := authority.RootIdentity{
		Device: "1",
		Inode:  "3",
	}
	check := snapshot.AccessCheck{
		ComputerGeneration: 4,
		BuildID:            "current",
		RootIdentity:       root,
	}
	ready := snapshot.Readiness{
		Reachable: snapshot.Reachable,
		Verified: &snapshot.Verification{
			ConfigRevision: 4,
			BuildID:        "current",
		},
	}
	unknown, offline := ready, ready
	unknown.OutcomeUnknown = true
	offline.Reachable = snapshot.Unreachable
	oldBuild, oldGeneration := check, check
	oldBuild.BuildID = "old"
	oldGeneration.ComputerGeneration--
	for _, row := range []struct {
		name     string
		commands authority.Commands
		policy   authority.FilePolicy
		check    *snapshot.AccessCheck
		ready    snapshot.Readiness
		want     bool
	}{
		{"Full", authority.FullCommands, authority.RootScopedFiles, &check, ready, true},
		{"restricted", authority.WorkspaceCommands, authority.RootScopedFiles, &check, ready, true},
		{"no commands", authority.NoCommands, authority.RootScopedFiles, &check, ready, true},
		{"another build", authority.FullCommands, authority.RootScopedFiles, &oldBuild, ready, false},
		{"another generation", authority.FullCommands, authority.RootScopedFiles, &oldGeneration, ready, false},
		{"no check", authority.FullCommands, authority.RootScopedFiles, nil, ready, false},
		{"unknown outcome", authority.FullCommands, authority.RootScopedFiles, &check, unknown, false},
		{"unreachable", authority.FullCommands, authority.RootScopedFiles, &check, offline, false},
		{"legacy", authority.WorkspaceCommands, authority.LegacyProtectedFiles, &check, ready, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			computer := snapshot.Computer{
				Generation: 4,
				Commands:   row.commands,
				FilePolicy: row.policy,
				Workspaces: []snapshot.Workspace{
					{WorkspaceID: firstID, RootIdentity: &root, AccessCheck: row.check},
					{WorkspaceID: secondID, RootIdentity: &root},
				},
			}
			want := map[string]bool{}
			if row.want {
				want[firstID] = true
			}
			if got := Sandboxed(computer, row.ready, "current"); !maps.Equal(got, want) {
				t.Fatalf("sandboxed = %v, want %v", got, want)
			}
		})
	}
}

func TestSandboxedAcceptsSavedProofFromAnotherRunningBuild(t *testing.T) {
	root := authority.RootIdentity{
		Device: "1",
		Inode:  "3",
	}
	check := snapshot.AccessCheck{
		ComputerGeneration: 4,
		BuildID:            "A",
		RootIdentity:       root,
	}
	computer := snapshot.Computer{
		Generation: 4,
		Commands:   authority.FullCommands,
		FilePolicy: authority.RootScopedFiles,
		Workspaces: []snapshot.Workspace{{WorkspaceID: firstID, RootIdentity: &root, AccessCheck: &check}},
	}
	ready := snapshot.Readiness{
		Reachable: snapshot.Reachable,
		Verified: &snapshot.Verification{
			ConfigRevision: 4,
			BuildID:        "A",
		},
	}
	if !Sandboxed(computer, ready, "A")[firstID] {
		t.Fatal("expected proof for the matching build")
	}
	for _, build := range []string{"B", ""} {
		if got := Sandboxed(computer, ready, build); len(got) != 0 {
			t.Errorf("running build %q accepted proof from A: %v", build, got)
		}
	}
}
