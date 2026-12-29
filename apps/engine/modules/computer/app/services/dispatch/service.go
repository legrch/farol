// Package dispatch runs the tool calls of one connector connection: it joins as
// a member, decides what a call may do and what its outcome counts as, and
// leaves once with the word on every effect that has no known outcome.
package dispatch

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// Dependencies are what the service needs. All are required.
type Dependencies struct {
	Entry  client.MemberEntry
	Tools  capability.ToolEntry
	Timers client.Timers
	// WithTimeout is context.WithTimeout.
	WithTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)
}

// Service opens sessions.
type Service struct{ dependencies Dependencies }

// New returns a service over its dependencies.
func New(dependencies Dependencies) *Service { return &Service{dependencies: dependencies} }
