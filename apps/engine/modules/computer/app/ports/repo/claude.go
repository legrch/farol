package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
)

// ClaudeLaunch names the local connector's current launch. Read returns nil
// when absent. Withdraw removes only an exact match.
type ClaudeLaunch interface {
	ReadLaunch(context.Context) (*claude.Launch, error)
	PublishLaunch(context.Context, claude.Launch) error
	WithdrawLaunch(context.Context, claude.Launch) error
}
