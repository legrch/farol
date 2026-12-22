package boot

import (
	"os"
	"time"

	"github.com/legrch/farol/modules/release/app/services/execution"
	"github.com/legrch/farol/modules/release/app/services/input"
	installapp "github.com/legrch/farol/modules/release/app/services/install"
	"github.com/legrch/farol/modules/release/app/services/protocol"
	"github.com/legrch/farol/modules/release/app/services/recovery"
	updaterapp "github.com/legrch/farol/modules/release/app/services/updater"
	"github.com/legrch/farol/modules/release/app/services/wait"
	installcommand "github.com/legrch/farol/modules/release/command/install"
	"github.com/legrch/farol/modules/release/command/launcher"
	slotcommand "github.com/legrch/farol/modules/release/command/slot"
	updatercommand "github.com/legrch/farol/modules/release/command/updater"
	desktoplauncher "github.com/legrch/farol/modules/release/infra/native/desktop"
	inputnative "github.com/legrch/farol/modules/release/infra/native/input"
	installnative "github.com/legrch/farol/modules/release/infra/native/install"
	protocolnative "github.com/legrch/farol/modules/release/infra/native/protocol"
	slotnative "github.com/legrch/farol/modules/release/infra/native/slot"
	updaternative "github.com/legrch/farol/modules/release/infra/native/updater"
)

// The command table registers Release's commands; each function here composes
// what one of them depends on.

func releaseLauncher() launcher.Dependencies {
	return launcher.Dependencies{Executable: os.Executable, Launch: desktoplauncher.Run}
}

func releaseUpdater() *updaterapp.Service {
	return updaterapp.New(updaterapp.Dependencies{Custody: updaternative.Custody{Waits: wait.Waits{}}, Installation: updaternative.Installation{}, Clock: updaternative.Clock{}, Gates: updaternative.Gates{}, Protocols: protocol.Binder{Parser: input.NewRequests(inputnative.JSONDecoder{}), Codec: protocolnative.JSONCodec{}}, Milestones: execution.Milestones{}, Recovery: recovery.Policies{}, Waits: wait.Waits{}})
}

func releaseClosedHelper() updatercommand.Dependencies {
	return updatercommand.Dependencies{Closed: releaseUpdater().Closed, Now: time.Now}
}

func releaseLiveHelper() updatercommand.Dependencies {
	return updatercommand.Dependencies{Live: releaseUpdater().Live, Now: time.Now}
}

func releaseSlot() slotcommand.Dependencies[*slotnative.Publisher] {
	return slotcommand.Dependencies[*slotnative.Publisher]{BuildID: BuildID, Open: slotnative.New}
}

func releaseInstall() installcommand.Dependencies {
	return installcommand.Dependencies{Swap: installapp.New(installapp.Dependencies{Host: installnative.Host{}, Files: installnative.Files{}, Profile: installnative.Profile{}, Processes: installnative.Processes{}}).Swap}
}
