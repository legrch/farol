package connection

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Event is one event of the host.
type Event string

const (
	sleep   Event = "sleep"
	wake    Event = "wake"
	network Event = "network"
	// sample asks for a check now.
	sample Event = "sample"
)

// Signal tells the supervision and what Farol does by itself about the event. It
// waits for no check. What a check found is told by Watch.
func (s *Capability) Signal(ctx context.Context, event Event) {
	switch event {
	case sleep:
		s.deps.Starts.Signal(ctx, capabilityport.ConnectionSuspended)
		s.deps.Resume.Suspend()
	case wake:
		s.deps.Starts.Signal(ctx, capabilityport.ConnectionResumed)
		s.deps.Resume.Wake()
		s.check()
	case network, sample:
		s.check()
	}
}
