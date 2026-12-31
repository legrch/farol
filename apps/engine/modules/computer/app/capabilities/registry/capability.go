// Package registry offers the tools of one connector connection: their list and
// the call of one by name. It reads both from the one table of package
// catalogue, asks the engine over the connection and says what came of it. An
// effect is sent once and never again by this package: where its answer is lost
// the outcome stays unknown.
package registry

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// clock is the time that deadlines and waits are measured by.
type clock interface{ Now() time.Time }

// Dependencies are the registry's ports, all of them required.
type Dependencies struct {
	Shapes   client.Shapes
	IDs      client.IDs
	Timers   client.Timers
	Clock    clock
	Journals client.JournalEntry
}

// Capability opens a registry for each connection.
type Capability struct{ dependencies Dependencies }

// New returns the entry over its dependencies.
func New(dependencies Dependencies) *Capability { return &Capability{dependencies: dependencies} }
