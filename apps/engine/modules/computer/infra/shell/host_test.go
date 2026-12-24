package shell

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/fence"
)

func TestHostKeepsPackagedSupportAndNeedsTheJournal(t *testing.T) {
	launch := Launch{ChildLaunchID: "child", Home: "/home/owner", SettingsMutations: true}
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
	for name, refused := range map[string]Launch{"no child": {Home: "/home/owner", SettingsMutations: true}, "no journal": {ChildLaunchID: "child", Home: "/home/owner"}} {
		if Host(nil, refused) != nil {
			t.Error(name)
		}
	}
}

func TestFencedFactoryPinsTheMeasuredHost(t *testing.T) {
	root := port.Root{Path: "/home/owner/.farol/computer", Device: "1", Inode: "9"}
	config := Config{RuntimeID: "child", Home: "/home/owner", fenced: true}
	system := fence.System{Engine: fence.Pin{Path: "/opt/farol", SHA256: "e"}, Tools: []fence.Pin{{Path: fence.Shell, SHA256: "a"}, {Path: "/usr/bin/git", SHA256: "b"}}}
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
	for name, change := range map[string]func(*Config, *port.Root){
		"runtime": func(c *Config, _ *port.Root) { c.RuntimeID = "a/b" },
		"home":    func(c *Config, _ *port.Root) { c.Home = "home" },
		"state":   func(_ *Config, r *port.Root) { r.Inode = "0" },
	} {
		c, r := config, root
		change(&c, &r)
		if f, err := newFenced(context.Background(), c, fixedClock{}, r, validID); f != nil || !errors.Is(err, ErrUnavailable) {
			t.Error(name, err)
		}
	}
}

// admitted is a lease over one snapshot.
type admitted struct {
	capability.Execution
	snapshot port.AccessSnapshot
	deadline time.Time
}

func (a admitted) Deadline() time.Time { return a.deadline }
func (a admitted) Binding() peer.TaskBinding {
	return peer.TaskBinding{Identity: a.snapshot.Participant.Grant.Identity, ParticipantID: a.snapshot.Participant.ParticipantID}
}
func (a admitted) WithSnapshot(_ context.Context, _ string, inspect func(port.AccessSnapshot) error) error {
	return inspect(a.snapshot)
}

func TestARefusedFencedSelectionKeepsNoDirectory(t *testing.T) {
	now := time.Now()
	participant := authority.Participant{ParticipantID: "participant", Role: authority.Agent, MutationOwnership: authority.TaskOwnership,
		Grant: authority.Grant{Identity: authority.Identity{OwnerID: "owner", TaskID: "task", SessionID: "session"}, ComputerID: "computer", ComputerGeneration: 1, AuthorityID: "authority",
			Policy: authority.Policy{ExpiresAt: now.Add(time.Hour), FilePolicy: authority.RootScopedFiles, Capabilities: []authority.Capability{authority.Shell}, Commands: authority.WorkspaceCommands,
				Workspaces: []authority.Scope{{WorkspaceID: "work", Root: "/approved/work", Mode: authority.Subtree, Access: authority.WriteAccess}}}}}
	approval := authority.Approval{ExpiresAt: now.Add(time.Hour), OwnerID: "owner", ComputerID: "computer", Generation: 1, FilePolicy: authority.RootScopedFiles, Commands: authority.WorkspaceCommands,
		Capabilities: []authority.Capability{authority.Shell},
		Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/approved/work", RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"},
			Access: authority.WriteAccess, ShellVerified: true}}}
	lease := admitted{snapshot: port.AccessSnapshot{Participant: &participant, Approval: &approval}, deadline: now.Add(time.Minute)}
	for _, fenced := range []bool{true, false} {
		path := filepath.Join(t.TempDir(), "farol-shell-1")
		system := fence.System{Tools: []fence.Pin{{Path: fence.Shell}}}
		f := fencedFactory(context.Background(), Config{RuntimeID: "child", Home: "/home/owner", fenced: fenced}, fixedClock{now: now},
			port.Root{Path: "/home/owner/.farol/computer", Device: "1", Inode: "9"}, validID, system)
		f.scratch = func(context.Context) (Scratch, error) { return Scratch{Path: path}, os.Mkdir(path, 0o700) }
		gone := errors.New("the root is gone")
		f.rootIdentity = func(string) (authority.RootIdentity, error) { return authority.RootIdentity{}, gone }
		if prepared, _, err := f.Select(context.Background(), lease, client.ShellInput{WorkspaceID: "work", RelativeCwd: ".", Command: "true"}); prepared != nil || !errors.Is(err, gone) {
			t.Fatal(err)
		}
		if _, err := os.Lstat(path); os.IsNotExist(err) != fenced {
			t.Error(fenced, err)
		}
	}
}
