package connection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// CommandedCommand says that a command which this service does not run begins,
// or that it was answered.
type CommandedCommand struct{ Answered bool }

// CommandedResult is its answer.
type CommandedResult struct{}

// Commanded expires what was observed as such a command begins, and looks again
// once it was answered: it may have left a file mark or ended one, or found the
// transport failed.
func (s *Service) Commanded(ctx context.Context, command CommandedCommand) (*CommandedResult, error) {
	if command.Answered {
		s.deps.Resume.Answered()
		s.followUp()
	} else {
		s.cancelOwed()
		s.deps.Starts.Signal(ctx, capability.ConnectionChanging)
	}
	s.move()
	return &CommandedResult{}, nil
}
