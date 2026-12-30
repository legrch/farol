package host

// Kind is what one entry is, as the desktop names its own reservations.
type Kind string

const (
	chatTask  Kind = "chatgpt-task"
	codexTask Kind = "codex-host-task"
	edit      Kind = "workspace-mutation"
)

// Admission is what became of one entry.
type Admission string

const (
	// recorded: the task or edit is under way until it is left.
	recorded Admission = "entered"
	// busy: a quiet drain holds tasks and edits off; nothing was
	// entered.
	busy Admission = "busy"
	// Closed: nothing is admitted; nothing was entered.
	Closed Admission = "closed"
	// Conflict: the operation is entered as another kind; nothing changed.
	Conflict Admission = "conflict"
)

// once is a release that counts at its first call only.
func (s *Service) once(release func()) func() {
	released := false
	return func() {
		s.mu.lock()
		defer s.mu.unlock()
		if !released {
			released = true
			release()
		}
	}
}

// acquireQuiet returns a once-only release, or nil if acquisition failed.
// It takes the desktop's quiet in the one step that entries are taken in: it
// stands only where no task, edit or configuration request is under way, and
// while it stands nothing enters. Pushes are taken all the same, a
// Quit's included.
func (s *Service) acquireQuiet() func() {
	s.mu.lock()
	defer s.mu.unlock()
	held := s.held.Configuring || len(s.entries) > 0
	if held || s.closed() {
		return nil
	}
	s.quiet++
	return s.once(func() { s.quiet-- })
}
