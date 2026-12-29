package resume

import (
	"context"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// StoppedCommand says that the ordinary Stop was answered, and whether the
// settings took it where it was the owner's.
type StoppedCommand struct{ Record connector.StopRecord }

// StoppedResult is its answer.
type StoppedResult struct{}

// Stopped ends one Stop and looks again, as after any command. An owner's Stop
// that the settings did not take holds every start from here on.
func (s *Service) Stopped(_ context.Context, command StoppedCommand) (*StoppedResult, error) {
	s.mu.lock()
	s.stopping = max(s.stopping-1, 0)
	if command.Record != 0 {
		s.endedBy = byOwner
	}
	if command.Record == connector.StopSaved || command.Record == connector.StopUnsaved {
		s.unsaved = command.Record == connector.StopUnsaved
	}
	s.mu.unlock()
	s.observe()
	return &StoppedResult{}, nil
}
