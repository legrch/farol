package settings

import "context"

// StartRestoreCommand asks for a Restore that the caller does not wait for.
type StartRestoreCommand struct{}

// StartRestoreResult says nothing: what comes of it is shown.
type StartRestoreResult struct{}

// StartRestore runs Restore beside a caller that may not wait for the disk, the
// turn or the publication, and before it brings the mark to what it is to say
// where that failed. One is under way at a time, and StopOwnWork joins it.
func (s *Service) StartRestore(ctx context.Context, _ StartRestoreCommand) (*StartRestoreResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	late := s.unmarked && !s.stopped && !s.quiet && !s.deps.Now().Before(s.remark)
	if s.restoring != nil || !late && !s.due() {
		return &StartRestoreResult{}, nil
	}
	over := make(chan struct{})
	s.restoring = over
	go func() {
		defer func() {
			s.mu.lock()
			s.restoring = nil
			s.mu.unlock()
			close(over)
		}()
		if late {
			s.turn.lock()
			s.record()
			s.turn.unlock()
		}
		_, _ = s.Restore(context.WithoutCancel(ctx), RestoreCommand{})
	}()
	return &StartRestoreResult{}, nil
}
