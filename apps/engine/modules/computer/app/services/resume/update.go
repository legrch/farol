package resume

import (
	"context"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// CalledOffCommand is one update's drain, told after the update was called off
// and its admissions were given back.
type CalledOffCommand struct {
	// WasRunning: the connector ran when the update took it.
	WasRunning bool
	// Before is the document before the drain, Stopped the one that the drain's
	// record published.
	Before, Stopped *document.Object
}

// CalledOffResult is what became of the connection.
type CalledOffResult struct{ Outcome Outcome }

// CalledOff gives the connection back only for exactly the drained record the
// update made, once. Any later write wins.
func (s *Service) CalledOff(ctx context.Context, command CalledOffCommand) (*CalledOffResult, error) {
	s.mu.lock()
	turn := s.enqueue(func(stops uint64) Outcome { return s.restore(command, stops) })
	s.mu.unlock()
	outcome, err := await(ctx, turn)
	if err != nil {
		return nil, err
	}
	return &CalledOffResult{outcome}, nil
}

func (s *Service) restore(command CalledOffCommand, stops uint64) Outcome {
	held := s.current()
	if command.Before == nil || command.Stopped == nil || held == nil {
		return Skipped
	}
	before, unread := settings.Restorable(command.Before)
	stopped, unstopped := settings.Restorable(command.Stopped)
	now, unheld := settings.Restorable(held)
	drained := connector.Drain{WasRunning: command.WasRunning, Before: before, Stopped: stopped}
	if unread != nil || unstopped != nil || unheld != nil || s.deps.Desktop.Facts().Closed ||
		!drained.Resumes(now) || s.given == stopped.Settings.Revision {
		return Skipped
	}
	s.given = stopped.Settings.Revision
	return s.start(stops, false)
}
