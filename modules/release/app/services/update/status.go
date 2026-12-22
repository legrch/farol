package update

import (
	"context"

	rules "github.com/legrch/farol/modules/release/domain/update"
)

type StatusQuery struct{}

// StatusResult is one consistent observation. It grants nothing.
type StatusResult struct {
	View        rules.View
	Quit        rules.QuitState
	HandoffSafe bool
	// Pending counts the callers still waiting for their command.
	Pending int
	// Lost is set once the desktop channel was lost.
	Lost bool
}

func (s *Service) Status(context.Context, StatusQuery) (*StatusResult, error) {
	s.gate.Lock()
	defer s.gate.Unlock()
	pending := 0
	for _, joined := range s.waiters {
		pending += len(joined)
	}
	return &StatusResult{
		View: s.state.View(), Quit: s.state.Quit(), HandoffSafe: s.state.HandoffSafe(),
		Pending: pending, Lost: s.lost,
	}, nil
}
