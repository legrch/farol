package audit

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// StopCommand begins the record of the core's own stop.
type StopCommand struct{}

// StopResult reports whether the start is on disk.
type StopResult struct{ Recorded bool }

// Stop writes the start of the core's stop, once. Its end is written by Stopped
// when the other owners closed; without it the start stays unanswered.
func (s *Service) Stop(ctx context.Context, _ StopCommand) (*StopResult, error) {
	if err := s.open(); err != nil {
		return nil, err
	}
	if err := ready(ctx); err != nil {
		return nil, err
	}
	s.Gate.Lock()
	defer s.Gate.Unlock()
	if s.stopping != nil {
		return &StopResult{}, nil
	}
	start := audit.Stopping(s.Repository.NewID(), s.Repository.NewID(), s.Clock.Now().UnixMilli())
	s.stopping = &start
	return &StopResult{Recorded: s.appendOwn(start)}, nil
}
