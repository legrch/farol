// Package journal is the recording side of the operations log in a process that
// serves a connector. The engine alone reads and writes the log and decides
// every row; this process hands it events. Recording never waits and never
// fails the call it records: events wait in a bounded queue and are sent in
// order, one batch at a time. A batch whose answer is not known is counted as
// lost and is never sent again.
package journal

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// clock is the time that records carry.
type clock interface{ Now() time.Time }

// Dependencies are what a journal needs. All are required.
type Dependencies struct {
	IDs    client.IDs
	Timers client.Timers
	Clock  clock
	// WithTimeout is context.WithTimeout.
	WithTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)
}

// Capability opens a journal for each connection.
type Capability struct{ dependencies Dependencies }

// New returns the entry over its dependencies.
func New(dependencies Dependencies) *Capability { return &Capability{dependencies: dependencies} }
