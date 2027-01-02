package shell

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/pkg/fence"
)

func TestHostKeepsPackagedSupportAndNeedsTheJournal(t *testing.T) {
	launch := Launch{
		ChildLaunchID:     "child",
		Home:              "/home/owner",
		SettingsMutations: true,
	}
	packaged := &Config{RuntimeID: "packaged"}
	if Host(packaged, launch) != packaged {
		t.Fatal("packaged support was replaced")
	}
	got := Host(nil, launch)
	if (got != nil) != fence.Supported {
		t.Fatal("platform", got)
	}
	if got != nil && (!got.fenced || got.RuntimeID != "child" || got.Home != "/home/owner") {
		t.Fatal(got)
	}
	for name, refused := range map[string]Launch{
		"no child": {
			Home:              "/home/owner",
			SettingsMutations: true,
		},
		"no journal": {
			ChildLaunchID: "child",
			Home:          "/home/owner",
		},
	} {
		if Host(nil, refused) != nil {
			t.Error(name)
		}
	}
}

func TestFencedFactoryPinsTheMeasuredHost(t *testing.T) {
	root := workspace.Root{
		Path:   "/home/owner/.farol/computer",
		Device: "1",
		Inode:  "9",
	}
	config := Config{
		RuntimeID: "child",
		Home:      "/home/owner",
		fenced:    true,
	}
	system := fence.System{
		Engine: fence.Pin{
			Path:   "/opt/farol",
			SHA256: "e",
		},
		Tools: []fence.Pin{{
			Path:   fence.Shell,
			SHA256: "a",
		}, {
			Path:   "/usr/bin/git",
			SHA256: "b",
		}},
	}
	f := fencedFactory(context.Background(), config, fixedClock{}, root, validID, system)
	pin, ok := bash(f.config.Support)
	if !ok || pin.Path != fence.Shell || pin.SHA256 != "a" || len(f.config.Support.Executables) != 2 || f.config.Support.Mechanism.SHA256 != "e" || f.config.Support.ProtectedBundle != nil || f.protectedState.Path != root.Path {
		t.Fatalf("%+v", f.config.Support)
	}
	if !fence.Supported {
		if f, err := newFenced(context.Background(), config, fixedClock{}, root, validID); f != nil || !errors.Is(err, ErrUnavailable) {
			t.Fatal("a platform without a fence has a shell", err)
		}
	}
	for name, change := range map[string]func(*Config, *workspace.Root){
		"runtime": func(c *Config, _ *workspace.Root) { c.RuntimeID = "a/b" },
		"home":    func(c *Config, _ *workspace.Root) { c.Home = "home" },
		"state":   func(_ *Config, r *workspace.Root) { r.Inode = "0" },
	} {
		c, r := config, root
		change(&c, &r)
		if f, err := newFenced(context.Background(), c, fixedClock{}, r, validID); f != nil || !errors.Is(err, ErrUnavailable) {
			t.Error(name, err)
		}
	}
}

// admitted is a lease over one snapshot. With a ceiling it also refuses as the
// real lease does: an ended context, a revocation, an approval that changed
// since the admission and a passed deadline.
type admitted struct {
	capabilityport.Execution
	snapshot authority.Snapshot
	deadline time.Time
	clock    clock.Clock
	ceiling  *authority.Approval
	revoked  bool
	// reading, when set, holds true while a snapshot callback runs.
	reading *bool
}

func (a admitted) Deadline() time.Time { return a.deadline }
func (a admitted) Binding() authority.Binding {
	return authority.Binding{
		Identity:      a.snapshot.Participant.Grant.Identity,
		ParticipantID: a.snapshot.Participant.ParticipantID,
	}
}
func (a admitted) WithSnapshot(ctx context.Context, params repoport.WithSnapshotParams) error {
	inspect := params.Inspect

	if a.ceiling != nil {
		switch {
		case ctx.Err() != nil:
			return authority.Fail("WORKSPACE_REQUEST_CANCELLED", "native-workspace")
		case a.revoked:
			return authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "connector-owner")
		case !authority.SameApprovalPolicy(*a.snapshot.Approval, *a.ceiling):
			return authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-policy")
		case a.clock.Now().After(a.deadline):
			return authority.Fail("AUTHORITY_EXPIRED", "computer-policy")
		}
	}
	if a.reading != nil {
		*a.reading = true
		defer func() { *a.reading = false }()
	}
	return inspect(a.snapshot)
}

func TestARefusedFencedSelectionKeepsNoDirectory(t *testing.T) {
	now := time.Now()
	participant := authority.Participant{
		ParticipantID:     "participant",
		Role:              authority.Agent,
		MutationOwnership: authority.TaskOwnership,
		Grant: authority.Grant{
			Identity: authority.Identity{
				OwnerID:   "owner",
				TaskID:    "task",
				SessionID: "session",
			},
			ComputerID:         "computer",
			ComputerGeneration: 1,
			AuthorityID:        "authority",
			Policy: authority.Policy{
				ExpiresAt:    now.Add(time.Hour),
				FilePolicy:   authority.RootScopedFiles,
				Capabilities: []authority.Capability{authority.Shell},
				Commands:     authority.WorkspaceCommands,
				Workspaces: []authority.Scope{{
					WorkspaceID: "work",
					Root:        "/approved/work",
					Mode:        authority.Subtree,
					Access:      authority.WriteAccess,
				}},
			},
		},
	}
	approval := authority.Approval{
		ExpiresAt:    now.Add(time.Hour),
		OwnerID:      "owner",
		ComputerID:   "computer",
		Generation:   1,
		FilePolicy:   authority.RootScopedFiles,
		Commands:     authority.WorkspaceCommands,
		Capabilities: []authority.Capability{authority.Shell},
		Workspaces: []authority.ApprovedWorkspace{{
			WorkspaceID: "work",
			Root:        "/approved/work",
			RootIdentity: authority.RootIdentity{
				Device: "1",
				Inode:  "2",
			},
			Access:        authority.WriteAccess,
			ShellVerified: true,
		}},
	}
	lease := admitted{
		snapshot: authority.Snapshot{
			Participant: &participant,
			Approval:    &approval,
		},
		deadline: now.Add(time.Minute),
	}
	for _, fenced := range []bool{true, false} {
		path := filepath.Join(t.TempDir(), "farol-shell-1")
		system := fence.System{Tools: []fence.Pin{{Path: fence.Shell}}}
		f := fencedFactory(context.Background(), Config{
			RuntimeID: "child",
			Home:      "/home/owner",
			fenced:    fenced,
		}, fixedClock{now: now},
			workspace.Root{
				Path:   "/home/owner/.farol/computer",
				Device: "1",
				Inode:  "9",
			}, validID, system)
		f.scratch = func(context.Context) (Scratch, error) { return Scratch{Path: path}, os.Mkdir(path, 0o700) }
		gone := errors.New("the root is gone")
		f.rootIdentity = func(string) (authority.RootIdentity, error) { return authority.RootIdentity{}, gone }
		if prepared, err := f.Select(context.Background(), capabilityport.SelectShellParams{Execution: lease,
			Input: process.ShellInput{
				Client:      identity.ChatGPT,
				WorkspaceID: "work",
				RelativeCwd: ".",
				Command:     "true",
			}}); prepared != nil || !errors.Is(err, gone) {
			t.Fatal(err)
		}
		if _, err := os.Lstat(path); os.IsNotExist(err) != fenced {
			t.Error(fenced, err)
		}
	}
}
