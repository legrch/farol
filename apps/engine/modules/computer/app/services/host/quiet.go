package host

import "context"

// QuietCommand asks to hold tasks and edits off while the connector is stopped.
type QuietCommand struct {
}

// QuietResult carries the release; Release is nil where something is under way
// or nothing is admitted. It may be called more than once.
type QuietResult struct{ Release func() }

// Quiet takes the desktop's quiet in the one step that entries are taken in: it
// stands only where no task, edit or configuration request is under way, and
// while it stands nothing enters. Pushes are taken all the same, a
// Quit's included.
func (s *Service) Quiet(_ context.Context, _ QuietCommand) (*QuietResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	held := s.held.Configuring || len(s.entries) > 0
	if held || s.closed() {
		return &QuietResult{}, nil
	}
	s.quiet++
	return &QuietResult{Release: s.once(func() { s.quiet-- })}, nil
}
