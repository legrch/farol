package supervise

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

type Deps struct {
	Desktop   client.Desktop
	Updater   client.Updater
	Installed update.Release
	Clock     clock.Clock
	Wait      func(context.Context, time.Duration) error
}

type Service struct {
	deps Deps
}

func New(deps Deps) *Service {
	return &Service{deps: deps}
}
