package session

import (
	"context"
	"time"
)

// OpenLimit returns the time when another Open is allowed, or nil if the
// window has room now. A caller that alone opens keeps that room as time passes.
func (s *Capability[A]) OpenLimit(ctx context.Context) (*time.Time, error) {
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.admission.Leave()
	if s.openAttemptAvailable() {
		return nil, nil
	}
	until := s.reopens()
	return &until, nil
}
