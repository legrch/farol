package connection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// What a run of Farol's own came to, where this owner decides it.
const (
	runSkipped = "skipped"
	runUnknown = "unknown"
	runWaiting = "waiting"
)

// LaunchCommand says that the desktop finished its start. Restarts are the starts
// of a lost connector that the cores before this one made.
type LaunchCommand struct {
	capability.ConnectionLaunch
	Restarts connector.Restarts
}

// LaunchResult is what the launch's own resume came to. Run is empty where it
// was refused.
type LaunchResult struct {
	Outcome
	Run string
}

// Launch resumes the saved connection, once. It is refused, and not spent, while
// the desktop has not pushed its facts or closed admission.
func (s *Service) Launch(ctx context.Context, command LaunchCommand) (*LaunchResult, error) {
	if s.deps.Desktop.Closed() {
		return &LaunchResult{Outcome: refused(connector.RefusedAuthority)}, nil
	}
	s.deps.Starts.Inherit(command.Restarts, command.Successor)
	run, err := s.deps.Resume.Launch(ctx, command.ConnectionLaunch)
	if err != nil {
		return nil, err
	}
	// A start that waits for something busy, or for a folder that is checked
	// again, is still the launch's own.
	_, restoring := s.deps.Resume.View(context.WithoutCancel(ctx))
	if run == runWaiting || restoring {
		s.mu.lock()
		s.launching = true
		s.mu.unlock()
	} else {
		s.deps.Starts.Launched()
	}
	s.takeWaited()
	s.move()
	return &LaunchResult{Outcome: ran(run), Run: run}, nil
}

// launched ends the launch whose start waited, once Farol no longer means to give
// the connection back: it was started, or the owner or a check ended it.
func (s *Service) launched() {
	s.mu.lock()
	s.launching = false
	s.mu.unlock()
	s.deps.Starts.Launched()
}

func ran(run string) Outcome {
	if run == runUnknown {
		return Outcome{Status: Unknown, Code: string(connector.RefusedUnknown)}
	}
	return Outcome{Status: Done}
}

// CalledOffCommand says that the update of that drain was called off and that
// its admissions were given back.
type CalledOffCommand struct{ Drain string }

// CalledOffResult is what became of the connection.
type CalledOffResult struct {
	Outcome
	Run string
}

// CalledOff gives the connection back for exactly that drain, once. A drain this
// process does not know gives back nothing: the next launch looks at what is
// saved. It is refused, and the drain not spent, while the desktop is closed: its
// word that it is open again may not have arrived yet.
func (s *Service) CalledOff(ctx context.Context, command CalledOffCommand) (*CalledOffResult, error) {
	if s.deps.Desktop.Closed() {
		return &CalledOffResult{Outcome: refused(connector.RefusedAuthority)}, nil
	}
	s.mu.lock()
	taken := s.drain
	if command.Drain == "" || command.Drain != s.drained {
		taken = nil
	}
	if taken != nil {
		s.drain, s.drained = nil, ""
	}
	s.mu.unlock()
	if taken == nil {
		return &CalledOffResult{Outcome: Outcome{Status: Done}, Run: runSkipped}, nil
	}
	run, err := s.deps.Resume.CalledOff(ctx, *taken)
	if err != nil {
		return nil, err
	}
	s.takeWaited()
	s.move()
	return &CalledOffResult{Outcome: ran(run), Run: run}, nil
}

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

// SupersedeCommand says that the owner took the connector over by hand.
type SupersedeCommand struct{}

// SupersedeResult is its answer.
type SupersedeResult struct{}

// Supersede keeps the launch's own resume from starting anything.
func (s *Service) Supersede(context.Context, SupersedeCommand) (*SupersedeResult, error) {
	s.deps.Resume.Supersede()
	return &SupersedeResult{}, nil
}
