package claude

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Pure approval evidence only. No shell runs and no native sandbox is tested.
func computerApproval() authority.Approval {
	return authority.Approval{
		OwnerID:      "owner",
		ComputerID:   "mac",
		Generation:   4,
		ExpiresAt:    time.Unix(1000, 0),
		FilePolicy:   authority.RootScopedFiles,
		Commands:     authority.FullCommands,
		Network:      authority.ApprovedNetwork,
		Capabilities: []authority.Capability{authority.List, authority.Read, authority.Search, authority.Verify, authority.Shell, authority.Write},
		Workspaces: []authority.ApprovedWorkspace{
			{
				WorkspaceID: secondID,
				Root:        "/second",
				Access:      authority.WriteAccess,
				RootIdentity: authority.RootIdentity{
					Device: "1",
					Inode:  "2",
				},
				GitMetadata: &authority.GitMetadata{
					GitDirectory:    "/second/.git",
					CommonDirectory: "/second/.git",
				},
				GitHistoryApproved: true,
				ShellVerified:      true,
			},
			{
				WorkspaceID: firstID,
				Root:        "/first",
				Access:      authority.ReadAccess,
				RootIdentity: authority.RootIdentity{
					Device: "1",
					Inode:  "3",
				},
				ShellVerified: true,
			},
			{WorkspaceID: otherID, Root: "/other", Access: authority.WriteAccess},
		},
		ExcludedPaths: []authority.Exclusion{
			{WorkspaceID: secondID, Path: "/second/private", RestrictionSource: authority.ComputerApprovalSource},
			{WorkspaceID: otherID, Path: "/other/private"},
			{WorkspaceID: secondID, Path: "/second/also"},
		},
	}
}

func choices() Grant {
	return Grant{
		Generation: 2,
		Enabled:    true,
		Folders:    []Folder{{firstID, authority.WriteAccess}, {secondID, authority.ReadAccess}},
		Commands:   authority.WorkspaceCommands,
	}
}

func TestCommandChoices(t *testing.T) {
	for _, row := range []struct {
		computer authority.Commands
		chosen   authority.Commands
		shell    bool
	}{
		{authority.NoCommands, authority.NoCommands, false},
		{authority.NoCommands, authority.WorkspaceCommands, false},
		{authority.VerificationCommands, authority.NoCommands, false},
		{authority.VerificationCommands, authority.WorkspaceCommands, false},
		{authority.WorkspaceCommands, authority.NoCommands, false},
		{authority.WorkspaceCommands, authority.WorkspaceCommands, true},
		{authority.FullCommands, authority.NoCommands, false},
		{authority.FullCommands, authority.WorkspaceCommands, true},
	} {
		for _, policy := range []authority.FilePolicy{authority.LegacyProtectedFiles, authority.RootScopedFiles} {
			for _, evidence := range []bool{false, true} {
				computer := computerApproval()
				computer.Commands = row.computer
				computer.Network = row.computer.Network()
				computer.FilePolicy = policy
				g := choices()
				g.Commands = row.chosen
				got, ok := Approve(g, computer, map[string]bool{
					firstID:  evidence,
					secondID: evidence,
				})
				shell := row.shell && evidence && policy == authority.RootScopedFiles
				commands := authority.NoCommands
				caps := []authority.Capability{authority.List, authority.Read, authority.Search}
				if shell {
					commands = authority.WorkspaceCommands
					caps = append(caps, authority.Shell)
				}
				if !ok || got.Commands != commands || got.Network != authority.NoNetwork || !slices.Equal(got.Capabilities, caps) ||
					len(got.Workspaces) != 2 || got.Workspaces[0].ShellVerified != shell || got.Workspaces[1].ShellVerified != shell {
					t.Errorf("computer=%s choice=%s policy=%q sandbox=%t: %+v", row.computer, row.chosen, policy, evidence, got)
				}
			}
		}
	}
}

func TestChosenFoldersAndEvidence(t *testing.T) {
	computer := computerApproval()
	before := computer.Clone()
	g := choices()
	sandboxed := map[string]bool{
		firstID:  true,
		secondID: true,
	}
	got, ok := Approve(g, computer, sandboxed)
	want := before.Clone()
	want.Workspaces = want.Workspaces[:2]
	want.Workspaces[0].GitHistoryApproved = false
	want.Workspaces[0].Access = authority.ReadAccess
	want.ExcludedPaths = []authority.Exclusion{before.ExcludedPaths[0], before.ExcludedPaths[2]}
	want.Network = authority.NoNetwork
	want.Commands = authority.WorkspaceCommands
	want.Capabilities = []authority.Capability{authority.List, authority.Read, authority.Search, authority.Shell}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	got.Workspaces[0].GitMetadata.GitDirectory = "changed"
	got.Workspaces[0].Root = "changed"
	got.ExcludedPaths[0].Path = "changed"
	got.Capabilities[0] = authority.Verify
	if !reflect.DeepEqual(computer, before) || !reflect.DeepEqual(g, choices()) || !reflect.DeepEqual(sandboxed, map[string]bool{
		firstID:  true,
		secondID: true,
	}) {
		t.Fatal("inputs changed")
	}
	g.Folders[1].Access = authority.WriteAccess
	writable, ok := Approve(g, computer, nil)
	if !ok || writable.Workspaces[0].Access != authority.WriteAccess || !slices.Equal(writable.Capabilities, []authority.Capability{authority.List, authority.Read, authority.Search, authority.Write}) {
		t.Fatalf("write: %+v", writable)
	}
}

func TestRefuseAbsentOrInvalidChoices(t *testing.T) {
	computer := computerApproval()
	disabled := choices()
	disabled.Enabled = false
	invalid := choices()
	invalid.Generation = 0
	unknown := choices()
	unknown.Folders = []Folder{{"00000000-0000-4000-8000-000000000004", authority.WriteAccess}}
	for _, g := range []Grant{disabled, invalid, unknown} {
		if got, ok := Approve(g, computer, nil); ok || !reflect.DeepEqual(got, authority.Approval{}) {
			t.Fatalf("accepted %+v", g)
		}
	}
	mixed := choices()
	mixed.Folders = append(mixed.Folders, unknown.Folders...)
	computer.ExcludedPaths = append(computer.ExcludedPaths, authority.Exclusion{
		WorkspaceID: unknown.Folders[0].WorkspaceID,
		Path:        "/removed/private",
	})
	got, ok := Approve(mixed, computer, nil)
	if !ok || len(got.Workspaces) != 2 || len(got.ExcludedPaths) != 2 || slices.Contains(got.Capabilities, authority.Write) {
		t.Fatal("an unknown folder changed the remaining approval")
	}
}

func TestCommandsRequireProofForBothFolders(t *testing.T) {
	computer := computerApproval()
	computer.ExcludedPaths = nil
	for _, id := range []string{firstID, secondID} {
		got, ok := Approve(choices(), computer, map[string]bool{id: true})
		if !ok || len(got.Workspaces) != 2 || got.Commands != authority.NoCommands ||
			slices.Contains(got.Capabilities, authority.Shell) || got.Workspaces[0].ShellVerified || got.Workspaces[1].ShellVerified {
			t.Errorf("only %s proven: %+v", id, got)
		}
	}
}

func TestRemovedFolderStillEnablesCommandsWhenAllRemainingFoldersAreProven(t *testing.T) {
	computer := computerApproval()
	computer.Workspaces = computer.Workspaces[:1]
	got, ok := Approve(choices(), computer, map[string]bool{
		firstID:  true,
		secondID: true,
	})
	if !ok || len(got.Workspaces) != 1 || got.Workspaces[0].WorkspaceID != secondID ||
		got.Workspaces[0].ShellVerified || got.Commands != authority.NoCommands ||
		!slices.Equal(got.Capabilities, []authority.Capability{authority.List, authority.Read, authority.Search}) {
		t.Fatal("expected only file access to the remaining folder", got)
	}
}

func TestApprovalAddsMissingComputerCapabilities(t *testing.T) {
	g := choices()
	g.Folders[1].Access = authority.WriteAccess
	for _, missing := range []authority.Capability{authority.List, authority.Read, authority.Search, authority.Shell, authority.Write} {
		t.Run(string(missing), func(t *testing.T) {
			computer := computerApproval()
			i := slices.Index(computer.Capabilities, missing)
			computer.Capabilities = slices.Delete(computer.Capabilities, i, i+1)
			got, ok := Approve(g, computer, map[string]bool{
				firstID:  true,
				secondID: true,
			})
			if missing == authority.List || missing == authority.Read || missing == authority.Search {
				if ok || !reflect.DeepEqual(got, authority.Approval{}) {
					t.Fatal("approved without required file capability", got)
				}
				return
			}
			if !ok || len(got.Workspaces) != 2 || slices.Contains(got.Capabilities, missing) {
				t.Fatal("expected the remaining capabilities", got)
			}
			if missing == authority.Write && (got.Workspaces[0].Access != authority.ReadAccess || got.Workspaces[1].Access != authority.ReadAccess || got.Commands != authority.WorkspaceCommands) {
				t.Fatal("expected read access and restricted commands", got)
			}
			if missing == authority.Shell && (got.Commands != authority.NoCommands || got.Workspaces[0].ShellVerified || got.Workspaces[1].ShellVerified || got.Workspaces[0].Access != authority.WriteAccess) {
				t.Fatal("expected write access without commands", got)
			}
		})
	}
}

func TestRemappingExceedsTheExclusionLimit(t *testing.T) {
	computer := computerApproval()
	computer.Workspaces[0].Root = "/other/second"
	computer.Workspaces[1].Root = "/other/second/first"
	computer.ExcludedPaths = nil
	for i := range authority.ApprovedExclusions / 2 {
		computer.ExcludedPaths = append(computer.ExcludedPaths, authority.Exclusion{
			WorkspaceID: otherID,
			Path:        fmt.Sprintf("/other/second/first/private%d", i),
		})
	}
	got, ok := Approve(choices(), computer, nil)
	if !ok || len(got.ExcludedPaths) != authority.ApprovedExclusions {
		t.Fatal("expected the exact limit", len(got.ExcludedPaths))
	}
	computer.ExcludedPaths = append(computer.ExcludedPaths, authority.Exclusion{
		WorkspaceID: otherID,
		Path:        "/other/second/extra",
	})
	if got, ok := Approve(choices(), computer, nil); ok || !reflect.DeepEqual(got, authority.Approval{}) {
		t.Fatal("accepted too many exclusions", len(got.ExcludedPaths))
	}
}

func TestNestedRemappedExclusionsConsumeTheLimit(t *testing.T) {
	computer := computerApproval()
	computer.Workspaces[0].Root = "/other/second"
	computer.ExcludedPaths = []authority.Exclusion{
		{WorkspaceID: otherID, Path: "/other/second/private/sub"},
		{WorkspaceID: otherID, Path: "/other/second/private"},
		{WorkspaceID: otherID, Path: "/other/second/private/another"},
		{WorkspaceID: otherID, Path: "/other/second/hidden/sub"},
		{WorkspaceID: secondID, Path: "/other/second/hidden"},
	}
	want := []authority.Exclusion{
		{WorkspaceID: secondID, Path: "/other/second/hidden"},
		{WorkspaceID: secondID, Path: "/other/second/private"},
	}
	got, ok := Approve(choices(), computer, nil)
	if !ok || !slices.Equal(got.ExcludedPaths, want) {
		t.Fatalf("got %v, want %v", got.ExcludedPaths, want)
	}
}

func TestExclusionsOfUnselectedFolders(t *testing.T) {
	for _, row := range []struct {
		path string
		want string
	}{
		{"/other/second/private", "/other/second/private"},
		{"/OTHER/SÉCOND/private", "/other/second/private"},
		{"/other/SECOND", "/other/second"},
		{"/OTHER", "/other/second"},
		{"/other/secondly", ""},
	} {
		computer := computerApproval()
		computer.Workspaces[0].Root = "/other/second"
		computer.ExcludedPaths = []authority.Exclusion{{
			WorkspaceID:       otherID,
			Path:              row.path,
			RestrictionSource: authority.ComputerApprovalSource,
		}}
		got, ok := Approve(choices(), computer, map[string]bool{
			firstID:  true,
			secondID: true,
		})
		shell := row.want == ""
		if !ok || len(got.Workspaces) != 2 || (got.Commands == authority.WorkspaceCommands) != shell ||
			slices.Contains(got.Capabilities, authority.Shell) != shell || got.Workspaces[0].ShellVerified != shell || got.Workspaces[1].ShellVerified != shell {
			t.Errorf("commands with exclusion %q: %+v", row.path, got)
		}
		var want []authority.Exclusion
		if !shell {
			want = []authority.Exclusion{{
				WorkspaceID:       secondID,
				Path:              row.want,
				RestrictionSource: authority.ComputerApprovalSource,
			}}
		}
		if !slices.Equal(got.ExcludedPaths, want) {
			t.Errorf("exclusion %q: got %v, want %v", row.path, got.ExcludedPaths, want)
		}
	}
}

func TestReadUnderExcludedFolder(t *testing.T) {
	computer := computerApproval()
	computer.Workspaces[0].Root = "/other/second"
	computer.ExcludedPaths = []authority.Exclusion{
		{WorkspaceID: otherID, Path: "/other/SECOND/private"},
		{WorkspaceID: secondID, Path: "/other/second/private"},
		{WorkspaceID: otherID, Path: "/other/SECOND/hidden"},
	}
	got, ok := Approve(choices(), computer, map[string]bool{
		firstID:  true,
		secondID: true,
	})
	if !ok {
		t.Fatal("no approval")
	}
	policy, ok := authority.ReadOnly(got, []string{secondID}, func(id string) bool {
		return id == secondID
	})
	if !ok {
		t.Fatal("no read policy")
	}
	now := time.Unix(900, 0)
	grant, err := authority.Derive(got, authority.Admission{
		Identity:           authority.Identity{OwnerID: got.OwnerID},
		ComputerID:         got.ComputerID,
		ComputerGeneration: got.Generation,
		Policy:             policy,
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	participant, err := authority.Create(*grant, authority.ParticipantAdmission{
		Role:              authority.Main,
		MutationOwnership: authority.NoOwnership,
	})
	if err != nil {
		t.Fatal(err)
	}
	action := authority.Action{
		Identity: grant.Identity,
		Operation: authority.Operation{
			Kind:        authority.Read,
			WorkspaceID: secondID,
			Path:        "/other/second/file",
		},
	}
	if err := authority.AuthorizeComputer(*participant, got, action, now); err != nil {
		t.Fatal(err)
	}
	action.Operation.Path = "/other/second/hidden/file"
	err = authority.AuthorizeComputer(*participant, got, action, now)
	if refusal, ok := err.(*domain.AuthorityFailure); !ok || !refusal.Excluded {
		t.Fatalf("expected the unselected folder's exclusion to refuse the read, got %v", err)
	}
}

func TestRestrictedParticipantUnderFullComputer(t *testing.T) {
	computer := computerApproval()
	g := choices()
	g.Folders = append(g.Folders, Folder{otherID, authority.WriteAccess})
	got, ok := Approve(g, computer, map[string]bool{
		firstID:  true,
		secondID: true,
		otherID:  true,
	})
	if !ok {
		t.Fatal("no approval")
	}
	now := time.Unix(900, 0)
	admission := authority.Admission{
		Identity: authority.Identity{
			OwnerID:   got.OwnerID,
			SessionID: "session",
			TaskID:    "task",
			TaskEpoch: 1,
		},
		ComputerID:         got.ComputerID,
		ComputerGeneration: got.Generation,
		AuthorityID:        "grant",
		Policy: authority.Policy{
			FilePolicy:   got.FilePolicy,
			Commands:     got.Commands,
			Network:      got.Network,
			Capabilities: got.Capabilities,
			ExpiresAt:    got.ExpiresAt,
			Workspaces: []authority.Scope{
				{WorkspaceID: secondID, Root: "/second", Mode: authority.Subtree, Access: authority.ReadAccess},
				{WorkspaceID: otherID, Root: "/other", Mode: authority.Subtree, Access: authority.WriteAccess},
			},
		},
	}
	grant, err := authority.Derive(got, admission, now)
	if err != nil {
		t.Fatal(err)
	}
	participant, err := authority.Create(*grant, authority.ParticipantAdmission{
		ParticipantID:     "main",
		Role:              authority.Main,
		MutationOwnership: authority.TaskOwnership,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		kind    authority.Capability
		allowed bool
	}{
		{authority.Shell, true}, {authority.Write, false}, {authority.NetworkUse, false},
	} {
		action := authority.Action{
			Identity: grant.Identity,
			Operation: authority.Operation{
				Kind:        row.kind,
				WorkspaceID: secondID,
				Path:        "/second/file",
			},
		}
		err := authority.AuthorizeComputer(*participant, got, action, now)
		if (err == nil) != row.allowed {
			t.Errorf("%s: allowed=%v, got %v", row.kind, row.allowed, err)
		}
	}
}
