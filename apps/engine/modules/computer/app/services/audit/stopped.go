package audit

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// StoppedCommand ends the record; Confirmed is that every other owner closed.
type StoppedCommand struct{ Confirmed bool }

// StoppedResult reports whether the end is on disk.
type StoppedResult struct{ Recorded bool }

// Stopped writes the end of a stop that Stop began, once.
func (s *Service) Stopped(ctx context.Context, command StoppedCommand) (*StoppedResult, error) {
	if err := s.open(); err != nil {
		return nil, err
	}
	if err := ready(ctx); err != nil {
		return nil, err
	}
	s.Gate.Lock()
	defer s.Gate.Unlock()
	if s.stopping == nil || s.stopped {
		return &StoppedResult{}, nil
	}
	s.stopped = true
	return &StoppedResult{Recorded: s.appendOwn(audit.Stopped(*s.stopping, s.Repository.NewID(), s.Clock.Now().UnixMilli(), command.Confirmed))}, nil
}
