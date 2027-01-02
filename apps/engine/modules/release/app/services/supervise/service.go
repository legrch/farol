package supervise

import (
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	clientport "github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

type Deps struct {
	Updater   clientport.Updater
	Installed update.Release
	Clock     clock.Clock
	Timers    clientport.Timers
}

type Service struct {
	deps Deps
	// desktop is the packaged child of one run of the launcher.
	desktop clientport.Desktop
}

func New(deps Deps, desktop clientport.Desktop) *Service {
	return &Service{
		deps:    deps,
		desktop: desktop,
	}
}
