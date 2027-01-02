package claude

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
)

func TestInstalledFindsTheLocalProfile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	current, root := Installed()
	repo, served := current.(*Repo)
	if !served || filepath.Base(repo.directory) != "secure-mcp-claude" || root != filepath.Join(repo.directory, "computer-authority") {
		t.Fatal("the installed profile was not found", current, root)
	}
}

func TestInstalledWithoutALocalProfileNeverHasALaunch(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	current, root := Installed()
	if root != "" {
		t.Fatal("a root without a profile", root)
	}
	if launch, err := current.ReadLaunch(context.Background()); launch != nil || err != nil {
		t.Fatal("a launch without a profile", launch, err)
	}
	for name, change := range map[string]func(context.Context, claude.Launch) error{
		"publish":  current.PublishLaunch,
		"withdraw": current.WithdrawLaunch,
	} {
		if err := change(context.Background(), claude.Launch{}); !errors.Is(err, domain.ErrLifecycleAbsent) {
			t.Fatal("an unserved launch was changed", name, err)
		}
	}
}
