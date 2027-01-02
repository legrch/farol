package bridge

import (
	"context"
	"time"
)

// LimitReached reports that the session has opened as often as its window
// admits, and when it opens again. Where it cannot be asked, or not within
// limitBound, the Open itself decides.
func (s *Capability) LimitReached(ctx context.Context) *time.Time {
	bounded, cancel := s.Deadlines.WithTimeout(ctx, limitBound)
	defer cancel()
	until, err := s.Sessions.OpenLimit(bounded)
	if err != nil || until == nil {
		return nil
	}
	return until
}
