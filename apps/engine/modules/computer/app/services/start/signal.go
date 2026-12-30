package start

import "context"

// SignalCommand passes one event.
type SignalCommand struct{ Signal Signal }

// SignalResult is its answer.
type SignalResult struct{}

// Signal applies the event. It starts no observation.
func (s *Service) Signal(ctx context.Context, command SignalCommand) (*SignalResult, error) {
	s.mu.lock()
	switch command.Signal {
	case suspended:
		s.supervision.Suspend()
		s.again = false
		s.mu.unlock()
		return &SignalResult{}, nil
	case resumed:
		s.supervision.Resume()
	case invalidated, suppressed:
		s.supervision.Invalidate()
		s.again = false
	case abandoned:
		s.abandoned = true
	case closed:
		s.supervision.Close()
		s.again = false
		s.closes++
	}
	close(s.wake)
	s.wake = make(chan struct{})
	s.mu.unlock()
	if command.Signal == closed {
		s.endLeftOnClose()
	}
	if command.Signal == suppressed {
		if original, captured := s.capture(ctx); captured {
			s.spend(original.key())
		}
	}
	return &SignalResult{}, nil
}

// Signal is one event of the host or the owner for the supervision.
type Signal uint8

const (
	// suspended expires what was observed; an admitted recovery waits.
	suspended Signal = iota + 1
	resumed
	// invalidated: a Stop, a settings change, or a Quit.
	invalidated
	// suppressed invalidates and never acts on the present runtime.
	suppressed
	// closed ends the supervision.
	closed
	// abandoned: the desktop is gone. It admits nothing more in this process.
	abandoned
)
