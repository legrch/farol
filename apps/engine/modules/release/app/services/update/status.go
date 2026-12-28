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

// Standing is where the updater of an engine stands: one observation, whether its
// initialize still runs, and the ports it was opened with.
type Standing struct {
	StatusResult
	Initializing bool
	Ports        rules.Ports
}

// Status observes the opened updater.
func (l *Lifetime) Status(ctx context.Context, query StatusQuery) (*Standing, error) {
	service, err := l.Opened()
	if err != nil {
		return nil, err
	}
	// Read before the observation, so one that says initialize ended also shows
	// what it left.
	initializing := true
	select {
	case <-l.initialized:
		initializing = false
	default:
	}
	observed, err := service.Status(ctx, query)
	if err != nil {
		return nil, err
	}
	// The ports never change once the updater is there.
	return &Standing{StatusResult: *observed, Initializing: initializing, Ports: l.ports}, nil
}
