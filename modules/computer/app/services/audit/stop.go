package audit

import (
	"context"

	"github.com/legrch/farol/modules/computer/domain/audit"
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

// appendOwn writes one entry of the log's own, never again when unconfirmed,
// and keeps the log within its limits as any append does: nothing may follow it.
func (s *Service) appendOwn(entry audit.Entry) bool {
	if s.Repository.Append([]audit.Entry{entry}) != nil {
		s.failed(1)
		return false
	}
	s.prune()
	s.publish()
	return true
}
