package container

import (
	"os"

	"github.com/legrch/farol/apps/engine/modules/release/inbound/cli/launcher"
	desktoplauncher "github.com/legrch/farol/apps/engine/modules/release/infra/native/desktop"
)

func ReleaseLauncher() launcher.Dependencies {
	return launcher.Dependencies{Executable: os.Executable, Launch: desktoplauncher.Run}
}
