// Package dispatch runs the tool calls of one connector connection: it joins as
// a member, decides what a call may do and what its outcome counts as, and
// leaves once with the word on every effect that has no known outcome.
package dispatch

import (
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// Deps are what the capability needs. Current and Root together enable local discovery.
type Deps struct {
	Entry     clientport.MemberEntry
	Current   repoport.ClaudeLaunch
	Root      string
	Tools     capabilityport.ToolEntry
	Timers    clientport.Timers
	Deadlines clock.Deadlines
}

// Capability opens sessions.
type Capability struct {
	dependencies Deps
}

// New is inert: nothing is opened before a session is asked for.
func New(dependencies Deps) *Capability {
	return &Capability{dependencies: dependencies}
}
