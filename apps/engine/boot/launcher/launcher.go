// Package launcher assembles the packaged app's desktop command.
package launcher

import (
	"github.com/legrch/farol/apps/engine/modules/release/app/services/supervise"
	"github.com/legrch/farol/apps/engine/modules/release/inbound/cli/launcher"
	"github.com/legrch/farol/apps/engine/modules/release/infra/clients/desktop"
	"github.com/legrch/farol/apps/engine/modules/release/infra/clients/sparkle"
	"github.com/legrch/farol/pkg/clock"
	"github.com/legrch/netgex/command"
)

// New uses the bundled backend path as the desktop's location anchor.
func New(backend string) command.Command {
	updater := sparkle.New(backend)
	child := desktop.New()
	return launcher.New(launcher.Deps{
		Executable: func() (string, error) { return backend, nil },
		Launch:     child.Launch,
		Tell:       child.Tell,
		Loop:       updater.Loop,
		Supervision: supervise.Deps{
			Updater:   updater,
			Installed: updater.Installed(),
			Clock:     clock.System{},
			Timer:     clock.System{}.Timer,
		},
	})
}
