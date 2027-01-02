// Package launcher assembles the packaged app's desktop command.
package launcher

import (
	"github.com/legrch/netgex/command"

	supervisesvc "github.com/legrch/farol/apps/engine/modules/release/app/services/supervise"
	launchercli "github.com/legrch/farol/apps/engine/modules/release/inbound/cli/launcher"
	desktopclient "github.com/legrch/farol/apps/engine/modules/release/infra/clients/desktop"
	sparkleclient "github.com/legrch/farol/apps/engine/modules/release/infra/clients/sparkle"
	"github.com/legrch/farol/pkg/assembly"
	systemclock "github.com/legrch/farol/pkg/clock"
)

// New uses the bundled backend path as the desktop's location anchor.
func New(backend string) command.Command {
	updater := sparkleclient.New(backend)
	child := desktopclient.New()
	return launchercli.New(assembly.Complete(launchercli.Deps{
		Executable: func() (string, error) { return backend, nil },
		Launch:     child.Launch,
		Tell:       child.Tell,
		Loop:       updater.Loop,
		Supervision: assembly.Complete(supervisesvc.Deps{
			Updater:   updater,
			Installed: updater.Installed(),
			Clock:     systemclock.System{},
			Timers:    systemclock.System{},
		}),
	}))
}
