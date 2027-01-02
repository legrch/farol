// Package log is the recording side of the operations log in a process that
// serves a connector. The engine alone reads and writes the log and decides
// every row; this process hands it events. Recording never waits and never
// fails the call it records: events wait in a bounded queue and are sent in
// order, one batch at a time. A batch whose answer is not known is counted as
// lost and is never sent again.
package log

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// Deps are what a log needs. All are required.
type Deps struct {
	IDs    clientport.IDs
	Timers clientport.Timers
	Clock  clock.Clock
	// WithTimeout is context.WithTimeout.
	WithTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)
}

// Capability opens the log for each connection.
type Capability struct {
	dependencies Deps
}

// New returns the entry over its dependencies.
func New(dependencies Deps) *Capability {
	return &Capability{dependencies: dependencies}
}
