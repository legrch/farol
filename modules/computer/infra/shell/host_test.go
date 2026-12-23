package shell

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/infra/fence"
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
