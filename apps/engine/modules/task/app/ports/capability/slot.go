package capability

import (
	"context"
	"time"
)

// HandoffLease takes one lease of a slot. It answers when the lease ends, and what
// tells whether it still stands.
type HandoffLease func(context.Context) (deadline time.Time, current func(context.Context) error, err error)

// HandoffSlot is one connector slot as a handoff call uses it: a read lease, a
// write lease, and whether its publication still names a task.
type HandoffSlot struct {
	Read, Write HandoffLease
	Published   func(context.Context) error
	// Stopped is asked with the context of a call. It answers what tells whether a
	// Stop stands against the connector that the call came over.
	Stopped func(call context.Context) func(context.Context) bool
}
