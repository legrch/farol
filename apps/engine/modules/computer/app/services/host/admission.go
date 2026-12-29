package host

// Kind is what one entry is, as the desktop names its own reservations.
type Kind string

const (
	ChatTask  Kind = "chatgpt-task"
	CodexTask Kind = "codex-host-task"
	Edit      Kind = "workspace-mutation"
)

// Admission is what became of one entry.
type Admission string

const (
	// Entered: the task or edit is under way until it is left.
	Entered Admission = "entered"
	// Busy: a quiet drain or an update holds tasks and edits off; nothing was
	// entered.
	Busy Admission = "busy"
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
