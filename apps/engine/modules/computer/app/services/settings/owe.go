package settings

import "context"

// OweCommand asks for a check also where nothing is published. Unfinished says that
// the journal holds a task the owner may have to stop.
type OweCommand struct{ Unfinished func() bool }

// OweResult is its answer.
type OweResult struct{}

// Owe has Unfinished asked once, when a chosen Codex first needs it.
func (s *Service) Owe(_ context.Context, command OweCommand) (*OweResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	s.measured.owed = once(command.Unfinished)
	return &OweResult{}, nil
}

// once asks at the first call, and answers every other with what that was told.
func once(ask func() bool) func() bool {
	asking, asked, answer := make(gate, 1), false, false
	return func() bool {
		asking.lock()
		defer asking.unlock()
		if !asked {
			asked, answer = true, ask()
		}
		return answer
	}
}
