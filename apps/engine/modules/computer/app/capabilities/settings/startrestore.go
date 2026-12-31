package settings

import "context"

// StartRestore asks for a Restore that the caller does not wait for: what comes
// of it is shown. It runs Restore beside a caller that may not wait for the disk, the
// turn or the publication, and before it brings the mark to what it is to say
// where that failed. One is under way at a time, and StopOwnWork joins it.
func (s *Capability) StartRestore(ctx context.Context) {
	s.mu.lock()
	defer s.mu.unlock()
	late := s.unmarked && !s.stopped && !s.quiet && !s.deps.Now().Before(s.remark)
	if s.restoring != nil || !late && !s.due() {
		return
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
		s.Restore(context.WithoutCancel(ctx))
	}()
}
