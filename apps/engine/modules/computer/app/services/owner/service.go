// Package owner serves the desktop owner's Full commands.
package owner

import (
	"context"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Deps are the ports of the owner's commands.
type Deps struct {
	Commands    capabilityport.OwnedCommands
	Valid       func(string) bool
	WithTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)
}

// Service lists and stops the Full commands for the owner. It asks for no
// connector, grant or setting.
type Service struct {
	d Deps
}

// New returns the service over d.
func New(d Deps) *Service {
	return &Service{d: d}
}
