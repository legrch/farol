package settings

import "context"

// Ready reports the current task assessment without waiting for a writer's turn.
func (s *Capability) Ready(ctx context.Context) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.held == nil || s.unread || s.fenced || s.quiet || ctx.Err() != nil {
		return false
	}
	return s.shown().Assessment.TaskReady
}
