package settings

import "context"

// Enable lets the measurements travel. A launch that turned no task control on
// leaves them out of every publication.
func (s *Capability) Enable(_ context.Context, on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.measured.enabled = on
}
