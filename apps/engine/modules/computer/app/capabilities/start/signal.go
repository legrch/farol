package start

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Signal applies one event to the supervision, which refuses none. It starts no
// observation.
func (s *Capability) Signal(ctx context.Context, event capabilityport.ConnectionEvent) {
	s.mu.Lock()
	switch event {
	// ConnectionSuspended expires what was observed; an admitted recovery waits.
	case capabilityport.ConnectionSuspended:
		s.supervision.Suspend()
		s.again = false
		s.mu.Unlock()
		return
	case capabilityport.ConnectionResumed:
		s.supervision.Resume()
	case capabilityport.ConnectionChanging, capabilityport.ConnectionStopping:
		s.supervision.Invalidate()
		s.again = false
	case capabilityport.ConnectionAbandoned:
		s.abandoned = true
	case capabilityport.ConnectionClosed:
		s.supervision.Close()
		s.again = false
		s.closes++
	}
	close(s.wake)
	s.wake = make(chan struct{})
	s.mu.Unlock()
	if event == capabilityport.ConnectionClosed {
		s.endLeftOnClose()
	}
	if event == capabilityport.ConnectionStopping {
		if original, captured := s.capture(ctx); captured {
			s.spend(original.key())
		}
	}
}
