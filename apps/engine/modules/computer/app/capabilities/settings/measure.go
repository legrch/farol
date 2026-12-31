package settings

import "context"

// Measure lets what is measured of the chosen Codex travel beside the saved facts
// where the launch may control tasks. One that may not still has it checked while
// unfinished says that the owner may have to stop a task an earlier one made. An
// absent owner measures nothing.
func (s *Capability) Measure(control bool, unfinished func() bool) {
	if s == nil {
		return
	}
	s.Enable(context.Background(), control)
	owe(s, unfinished)
}
