package session

import (
	"context"
	"time"
)

// OpenLimit asks whether the present window admits one more Open. reached: an
// Open asked now would be refused, and the window alone changes that, at until.
// It is asked before anything is stopped or written for an Open. Time only
// frees room, so a false answer still holds for a caller that alone opens.
func (s *Capability[A]) OpenLimit(ctx context.Context) (until time.Time, reached bool, err error) {
	if err := s.enter(ctx); err != nil {
		return time.Time{}, false, err
	}
	defer s.admission.Leave()
	if s.openAttemptAvailable() {
		return time.Time{}, false, nil
	}
	return s.reopens(), true, nil
}
