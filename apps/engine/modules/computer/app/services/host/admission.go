package host

import "context"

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
		return &EnterResult{Entered}, nil
	}
	switch {
	case s.closed():
		return &EnterResult{Closed}, nil
	case s.quiet > 0:
		return &EnterResult{Busy}, nil
	}
	s.entries[command.Operation] = command.Kind
	return &EnterResult{Entered}, nil
}

// LeaveCommand ends one task or edit.
type LeaveCommand struct{ Operation string }

// LeaveResult is its answer.
type LeaveResult struct{}

// Leave ends an entry. An operation that is not entered is no error.
func (s *Service) Leave(_ context.Context, command LeaveCommand) (*LeaveResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	delete(s.entries, command.Operation)
	return &LeaveResult{}, nil
}

// WorkCommand begins work that an update alone waits for: a call of the connector
// that changes a folder or starts a command, or a record in the settings.
type WorkCommand struct{}

// WorkResult carries the end of the work; Leave is nil where an update holds the
// desktop, and then nothing of the work may be done. It may be called more than
// once.
type WorkResult struct{ Leave func() }

// Work begins in the one step that the quiet of an update is taken in, so none
// begins between what that quiet counted and its end.
func (s *Service) Work(context.Context, WorkCommand) (*WorkResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	if s.updates > 0 {
		return &WorkResult{}, nil
	}
	s.work++
	return &WorkResult{Leave: s.once(func() { s.work-- })}, nil
}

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

// QuietCommand asks to hold tasks and edits off while the connector is stopped,
// or for an installed update.
type QuietCommand struct {
	// Update: an installed update asks. It may be the one that closed admission
	// or that a Quit applies, so a closed desktop does not refuse it, and the
	// desktop itself answers for an Agent. It holds off what
	// Work counts too, and waits for it while the desktop is open: once closed,
	// at Quit or to restore the earlier version, the stop of the connector does.
	Update bool
}

// QuietResult carries the release; Release is nil where something is under way
// or nothing is admitted. It may be called more than once.
type QuietResult struct{ Release func() }

// Quiet takes the desktop's quiet in the one step that entries are taken in: it
// stands only where no task, edit, Agent or configuration request is under
// way, and while it stands nothing enters. Pushes are taken all the same, a
// Quit's included.
func (s *Service) Quiet(_ context.Context, command QuietCommand) (*QuietResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	held := s.held.Configuring || len(s.entries) > 0
	if command.Update {
		held = held || s.work > 0 && !s.closed()
	} else {
		held = held || s.closed() || s.held.Agent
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
