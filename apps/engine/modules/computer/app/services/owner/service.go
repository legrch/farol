// Package owner serves the desktop owner's commands.
package owner

import (
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Deps are the ports of the owner's commands.
type Deps struct {
	Commands  capabilityport.OwnedCommands
	Deadlines clock.Deadlines
}

// Service lists and stops the commands for the owner. It asks for no
// connector, grant or setting.
type Service struct {
	d Deps
}

// New returns the service over d.
func New(d Deps) *Service {
	return &Service{d: d}
}
