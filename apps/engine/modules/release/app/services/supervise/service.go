package supervise

import (
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	clientport "github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

type Deps struct {
	Desktop   clientport.Desktop
	Updater   clientport.Updater
	Installed update.Release
	Clock     clock.Clock
	Timer     func(time.Duration) (<-chan time.Time, func() bool)
}

type Service struct {
	deps Deps
}

func New(deps Deps) *Service {
	return &Service{deps: deps}
}
