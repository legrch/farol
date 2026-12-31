// Package inspection records a child terminal.
package inspection

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

// Dependencies are the Chat-owned ports of the inspection service.
type Dependencies struct {
	Profiles  client.RecoveryProfiles
	Stores    repo.RecoveryStores
	Recorders capability.HandoffRecorders
	BuildID   string
	// Now is the clock the terminal record judges its reply's deadline on, the
	// one the command started that deadline from. Without it the record is
	// refused before any effect.
	Now func() time.Time
}

// Service runs the terminal recording sequence.
type Service struct{ deps Dependencies }

// New returns the inspection service over its ports.
func New(deps Dependencies) *Service {
	return &Service{deps: deps}
}
