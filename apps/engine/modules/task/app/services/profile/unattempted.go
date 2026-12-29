package profile

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// UnattemptedQuery is the outcome of one selected read selection.
type UnattemptedQuery struct {
	// Selected says a reader was produced.
	Selected bool
	Failure  error
}

type UnattemptedResult struct{ Unattempted bool }

// Unattempted reports whether a refused selection preceded any attempt of the
// selected read's provider client. The read slot is claimed BEFORE that client's
// factory and registration, so its absence under the same gate proves none was
// attempted. The clients of Chat turns and of the handoff are not the read's:
// Close ends them and reports their failures whatever this answers.
func (s *Service) Unattempted(_ context.Context, q UnattemptedQuery) (*UnattemptedResult, error) {
	if s == nil {
		return nil, task.ErrUnavailable
	}
	if q.Selected || q.Failure != task.ErrUnavailable {
		return &UnattemptedResult{}, nil
	}
	s.d.Gate.Lock()
	defer s.d.Gate.Unlock()
	return &UnattemptedResult{Unattempted: !s.d.Closed.Load() && s.read == nil}, nil
}
