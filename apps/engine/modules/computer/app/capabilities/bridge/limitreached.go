package bridge

import (
	"context"
	"time"
)

// LimitReached reports that the session has opened as often as its window
// admits, and when it opens again. Where it cannot be asked, or not within
// limitBound, the Open itself decides.
func (s *Capability) LimitReached(ctx context.Context) (time.Time, bool) {
	bounded, cancel := s.WithTimeout(ctx, limitBound)
	defer cancel()
	until, reached, err := s.Sessions.OpenLimit(bounded)
	if err != nil || !reached {
		return time.Time{}, false
	}
	return until, true
}
