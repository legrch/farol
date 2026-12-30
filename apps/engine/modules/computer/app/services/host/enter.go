package host

import "context"

// EnterCommand begins one task or edit under the desktop's operation ID.
type EnterCommand struct {
	Operation string
	Kind      Kind
}

// EnterResult is its answer.
type EnterResult struct{ Admission Admission }

// Enter records one task or edit. The same operation asked again is the same
// entry, whatever was closed or drained since: its first answer may be lost.
func (s *Service) Enter(_ context.Context, command EnterCommand) (*EnterResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	if kind, entered := s.entries[command.Operation]; entered {
		if kind != command.Kind {
			return &EnterResult{Conflict}, nil
		}
		return &EnterResult{recorded}, nil
	}
	switch {
	case s.closed():
		return &EnterResult{Closed}, nil
	case s.quiet > 0:
		return &EnterResult{busy}, nil
	}
	s.entries[command.Operation] = command.Kind
	return &EnterResult{recorded}, nil
}
