package host

import "context"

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
