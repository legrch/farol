package session

import (
	"context"
	"slices"
	"time"
)

// OpenLimitQuery asks whether the present window admits one more Open.
type OpenLimitQuery struct{}

// OpenLimitResult is its answer. Reached: an Open asked now would be refused,
// and the window alone changes that, at Until.
type OpenLimitResult struct {
	Reached bool
	Until   time.Time
}

// OpenLimit is asked before anything is stopped or written for an Open. Time
// only frees room, so a false answer still holds for a caller that alone opens.
func (s *Service[A]) OpenLimit(ctx context.Context, _ OpenLimitQuery) (*OpenLimitResult, error) {
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.admission.Leave()
	if s.openAttemptAvailable() {
		return &OpenLimitResult{}, nil
	}
	return &OpenLimitResult{Reached: true, Until: s.reopens()}, nil
}

// reopens is when the oldest attempt of a spent window leaves it.
func (s *Service[A]) reopens() time.Time {
	return slices.MinFunc(s.recentOpens, time.Time.Compare).Add(OpenWindow)
}

// openAttemptAvailable forgets claimed attempts older than OpenWindow and
// reports whether another fits. A clock that moved backwards keeps an attempt
// (a negative age is inside the window), so it can only delay, never widen.
func (s *Service[A]) openAttemptAvailable() bool {
	now := s.clock.Now()
	kept := s.recentOpens[:0]
	for _, at := range s.recentOpens {
		if now.Sub(at) < OpenWindow {
			kept = append(kept, at)
		}
	}
	s.recentOpens = kept
	return len(kept) < OpenBurst
}
