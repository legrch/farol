// Package registry offers the tools of one connector connection: their list and
// the call of one by name. It reads both from the one table of package
// catalogue, asks the engine over the connection and says what came of it. An
// effect is sent once and never again by this package: where its answer is lost
// the outcome stays unknown.
package registry

import (
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// Deps are the registry's ports, all of them required.
type Deps struct {
	// Client is fixed by the trusted MCP command at composition.
	Client identity.Client
	Shapes clientport.Shapes
	IDs    clientport.IDs
	Timers clientport.Timers
	Clock  clock.Clock
	Logs   clientport.LogEntry
}

// Capability opens a registry for each connection.
type Capability struct {
	dependencies Deps
}

// New returns the entry over its dependencies.
func New(dependencies Deps) *Capability {
	return &Capability{dependencies: dependencies}
}
