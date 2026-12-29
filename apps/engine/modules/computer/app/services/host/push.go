package host

import "context"

// PushCommand is one push of the desktop's part.
type PushCommand struct {
	// Counter orders the pushes of one desktop.
	Counter  uint64
	Snapshot Snapshot
}

// PushResult says whether the push was taken: one that is not newer than the
// newest changes nothing.
type PushResult struct{ Applied bool }

// Push takes the desktop's part as it now is.
func (s *Service) Push(_ context.Context, command PushCommand) (*PushResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	if s.pushed && command.Counter <= s.counter {
		return &PushResult{}, nil
	}
	s.pushed, s.counter = true, command.Counter
	s.held = command.Snapshot
	s.held.Resources = command.Snapshot.Resources.clone()
	s.quit = s.quit || command.Snapshot.Quit
	return &PushResult{Applied: true}, nil
}

func clone[T any](value *T) *T {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}
