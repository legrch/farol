package start

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Signal applies one event to the supervision, which refuses none. It starts no
// observation.
func (s *Capability) Signal(ctx context.Context, event capability.ConnectionEvent) {
	s.mu.Lock()
	switch event {
	// ConnectionSuspended expires what was observed; an admitted recovery waits.
	case capability.ConnectionSuspended:
		s.supervision.Suspend()
		s.again = false
		s.mu.Unlock()
		return
	case capability.ConnectionResumed:
		s.supervision.Resume()
	case capability.ConnectionChanging, capability.ConnectionStopping:
		s.supervision.Invalidate()
		s.again = false
	case capability.ConnectionAbandoned:
		s.abandoned = true
	case capability.ConnectionClosed:
		s.supervision.Close()
		s.again = false
		s.closes++
	}
	close(s.wake)
	s.wake = make(chan struct{})
	s.mu.Unlock()
	if event == capability.ConnectionClosed {
		s.endLeftOnClose()
	}
	if event == capability.ConnectionStopping {
		if original, captured := s.capture(ctx); captured {
			s.spend(original.key())
		}
	}
}
