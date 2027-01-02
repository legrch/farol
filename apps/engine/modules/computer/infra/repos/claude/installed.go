package claude

import (
	"context"
	"os"
	"path/filepath"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
)

// Installed is the local launch of the installed app and the root its lifecycle
// is kept under. Where no local profile is served, no launch is ever published
// and the root is empty.
func Installed() (repoport.ClaudeLaunch, string) {
	// Only the installed app serves a local profile. Dev and Preview have none yet.
	config, err := os.UserConfigDir()
	if err != nil {
		return unserved{}, ""
	}
	state := filepath.Join(config, "io.github.legrch.farol", "farol-state")
	current, err := New(state)
	if err != nil {
		return unserved{}, ""
	}
	return current, lifecyclerepo.LocalRoot(state)
}

type unserved struct{}

func (unserved) ReadLaunch(context.Context) (*claude.Launch, error) {
	return nil, nil
}

func (unserved) PublishLaunch(context.Context, claude.Launch) error {
	return domain.ErrLifecycleAbsent
}

func (unserved) WithdrawLaunch(context.Context, claude.Launch) error {
	return domain.ErrLifecycleAbsent
}
