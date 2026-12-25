package update

import (
	"context"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

type StatusQuery struct{}

// StatusResult is one consistent observation. It grants nothing.
type StatusResult struct {
	View rules.View
	// Automatic and OnQuit are the held choices, also when no port reads them,
	// which View leaves out then. Without a read port a choice is off until a
	// write says otherwise.
	Automatic   rules.Preference
	OnQuit      rules.Preference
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
		Automatic: s.state.AutomaticPreference(), OnQuit: s.state.OnQuitPreference(),
		Pending: pending, Lost: s.lost,
	}, nil
}
