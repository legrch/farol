// Package launcher assembles the packaged app's desktop command.
package launcher

import (
	"github.com/legrch/farol/apps/engine/modules/release/inbound/cli/launcher"
	"github.com/legrch/farol/apps/engine/modules/release/infra/clients/desktop"
	"github.com/legrch/netgex/command"
)

// New uses the bundled backend path as the desktop's location anchor.
func New(backend string) command.Command {
	return launcher.New(launcher.Deps{
		Executable: func() (string, error) { return backend, nil },
		Launch:     desktop.Run,
	})
}
