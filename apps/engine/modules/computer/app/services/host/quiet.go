package host

import "context"

// QuietCommand asks to hold tasks and edits off while the connector is stopped,
// or for an installed update.
type QuietCommand struct {
	// Update: an installed update asks. It may be the one that closed admission
	// or that a Quit applies, so a closed desktop does not refuse it. It holds
	// off what Work counts too, and waits for it while the desktop is open: once
	// closed, at Quit or to restore the earlier version, the stop of the
	// connector does.
	Update bool
}

// QuietResult carries the release; Release is nil where something is under way
// or nothing is admitted. It may be called more than once.
type QuietResult struct{ Release func() }

// Quiet takes the desktop's quiet in the one step that entries are taken in: it
// stands only where no task, edit or configuration request is under way, and
// while it stands nothing enters. Pushes are taken all the same, a
// Quit's included.
func (s *Service) Quiet(_ context.Context, command QuietCommand) (*QuietResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	held := s.held.Configuring || len(s.entries) > 0
	if command.Update {
		held = held || s.work > 0 && !s.closed()
	} else {
		held = held || s.closed()
	}
	if held || !s.pushed {
		return &QuietResult{}, nil
	}
	updates := 0
	if command.Update {
		updates = 1
	}
	s.quiet++
	s.updates += updates
	return &QuietResult{Release: s.once(func() { s.quiet--; s.updates -= updates })}, nil
}
