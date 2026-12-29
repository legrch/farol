package host

import "context"

// FactsQuery asks what is known now.
type FactsQuery struct{}

// FactsResult is the desktop's admissions at one moment.
type FactsResult struct {
	// Quit is a Closed that never ends.
	Closed, Quit, Configuring bool
	// Editing and Task: a workspace edit, or a ChatGPT or Codex host task, is
	// entered.
	Editing, Task, Fresh bool
	// Told is what the desktop named of the running app, not checked: whoever
	// runs something of it asks Resources.
	Told *Resources
}

// Facts answers from memory.
func (s *Service) Facts(context.Context, FactsQuery) (*FactsResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	if !s.pushed {
		return &FactsResult{Closed: true, Configuring: true, Editing: true, Task: true}, nil
	}
	result := &FactsResult{
		Closed: s.closed(), Quit: s.quit, Configuring: s.held.Configuring,
		Fresh: s.held.Fresh, Told: s.held.Resources.clone(),
	}
	for _, kind := range s.entries {
		if kind == Edit {
			result.Editing = true
		} else {
			result.Task = true
		}
	}
	return result, nil
}

// closed reports that nothing is admitted. The caller holds mu.
func (s *Service) closed() bool { return !s.pushed || s.quit || s.held.Update }
