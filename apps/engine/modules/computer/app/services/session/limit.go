package session

import (
	"context"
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
