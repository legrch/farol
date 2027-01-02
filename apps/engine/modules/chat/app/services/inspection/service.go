// Package inspection records a child terminal.
package inspection

import (
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

// Deps are the Chat-owned ports of the inspection service.
type Deps struct {
	Profiles  clientport.RecoveryProfiles
	Stores    repoport.RecoveryStores
	Recorders capabilityport.HandoffRecorders
	BuildID   string
	// Now is the clock the terminal record judges its reply's deadline on, the
	// one the command started that deadline from. Without it the record is
	// refused before any effect.
	Now func() time.Time
}

// Service runs the terminal recording sequence.
type Service struct {
	deps Deps
}

// New returns the inspection service over its ports.
func New(deps Deps) *Service {
	return &Service{deps: deps}
}
