// Package dispatch runs the tool calls of one connector connection: it joins as
// a member, decides what a call may do and what its outcome counts as, and
// leaves once with the word on every effect that has no known outcome.
package dispatch

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// Dependencies are what the capability needs. All are required.
type Dependencies struct {
	Entry  client.MemberEntry
	Tools  capability.ToolEntry
	Timers client.Timers
	// WithTimeout is context.WithTimeout.
	WithTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)
}

// Capability opens sessions.
type Capability struct{ dependencies Dependencies }

// New checks every dependency before a session can start.
func New(dependencies Dependencies) (*Capability, error) {
	switch {
	case dependencies.Entry == nil:
		return nil, failure.New(failure.Unavailable, "dispatch_missing_Entry")
	case dependencies.Tools == nil:
		return nil, failure.New(failure.Unavailable, "dispatch_missing_Tools")
	case dependencies.Timers == nil:
		return nil, failure.New(failure.Unavailable, "dispatch_missing_Timers")
	case dependencies.WithTimeout == nil:
		return nil, failure.New(failure.Unavailable, "dispatch_missing_WithTimeout")
	}
	return &Capability{dependencies: dependencies}, nil
}
