package connection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// SignalCommand passes one event.
type SignalCommand struct{ Event Event }

// SignalResult is its answer. What a check found is told by Watch.
type SignalResult struct{}

// Signal tells the supervision and what Farol does by itself about the event. It
// waits for no check.
func (s *Service) Signal(ctx context.Context, command SignalCommand) (*SignalResult, error) {
	switch command.Event {
	case sleep:
		s.deps.Starts.Signal(ctx, capability.ConnectionSuspended)
		s.deps.Resume.Suspend()
	case wake:
		s.deps.Starts.Signal(ctx, capability.ConnectionResumed)
		s.deps.Resume.Wake()
		s.check()
	case network, Sample:
		s.check()
	}
	return &SignalResult{}, nil
}

// Event is one event of the host.
type Event string
