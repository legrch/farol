package start

import "context"

// Signal is one event of the host or the owner for the supervision.
type Signal uint8

const (
	// Suspended expires what was observed; an admitted recovery waits.
	Suspended Signal = iota + 1
	Resumed
	// Invalidated: a Stop, a settings change, or a Quit.
	Invalidated
	// Suppressed invalidates and never acts on the present runtime.
	Suppressed
	// Closed ends the supervision.
	Closed
	// Abandoned: the desktop is gone. It admits nothing more in this process.
	Abandoned
)

// SignalCommand passes one event.
type SignalCommand struct{ Signal Signal }

// SignalResult is its answer.
type SignalResult struct{}

// Signal applies the event. It starts no observation.
func (s *Service) Signal(ctx context.Context, command SignalCommand) (*SignalResult, error) {
	s.mu.lock()
	switch command.Signal {
	case Suspended:
		s.supervision.Suspend()
		s.again = false
		s.mu.unlock()
		return &SignalResult{}, nil
	case Resumed:
		s.supervision.Resume()
	case Invalidated, Suppressed:
		s.supervision.Invalidate()
		s.again = false
	case Abandoned:
		s.abandoned = true
	case Closed:
		s.supervision.Close()
		s.again = false
		s.closes++
	}
	close(s.wake)
	s.wake = make(chan struct{})
	s.mu.unlock()
	if command.Signal == Closed {
		s.endLeftOnClose()
	}
	if command.Signal == Suppressed {
		if original, captured := s.capture(ctx); captured {
			s.spend(original.key())
		}
	}
	return &SignalResult{}, nil
}
