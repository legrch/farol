package connection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// What a run of Farol's own came to, where this owner decides it.
const (
	runSkipped = "skipped"
	runUnknown = "unknown"
	runWaiting = "waiting"
)

// LaunchCommand says that the desktop finished its start. MayStart is its word
// that a connector may start; without it a file mark is still looked after.
// Restarts are the starts of a lost connector that the cores before this one made.
type LaunchCommand struct {
	Environment, BuildEnvironment string
	PreviousRunClean, MayStart    bool
	// Successor: this core takes the place of one whose end the desktop saw.
	Successor bool
	Restarts  connector.Restarts
}

// LaunchResult is what the launch's own resume came to. Run is empty where it
// was refused, and Folders is nil where the folders were not looked at.
type LaunchResult struct {
	connection.Outcome
	Run     string
	Folders *connector.LaunchWithdrawal
}

// Launch withdraws the checks of the approved folders that are gone and then
// resumes the saved connection, once: a second call does nothing, also while the
// first is under way. Only a settled withdrawal lets a connector start. It is
// refused, and not spent, while the desktop has not pushed its facts or closed
// admission, also where that began during the withdrawal.
func (s *Capability) Launch(ctx context.Context, command LaunchCommand) (*LaunchResult, error) {
	if s.deps.Desktop.Facts().Closed {
		return &LaunchResult{Outcome: connection.Refused(domain.ErrConnectorAuthority)}, nil
	}
	s.mu.lock()
	repeated := s.spent
	s.spent, s.looks = true, s.looks || !repeated
	s.mu.unlock()
	if repeated {
		return &LaunchResult{Outcome: ran(runSkipped), Run: runSkipped}, nil
	}
	folders := s.deps.Folders.Withdraw(ctx)
	closed := s.deps.Desktop.Facts().Closed
	s.mu.lock()
	s.spent, s.looks = !closed, false
	s.mu.unlock()
	if closed {
		return &LaunchResult{Outcome: connection.Refused(domain.ErrConnectorAuthority), Folders: &folders}, nil
	}
	s.deps.Starts.Inherit(command.Restarts, command.Successor)
	// Nothing is started for a caller that left meanwhile.
	run, err := s.deps.Resume.Launch(ctx, capability.ConnectionLaunch{Environment: command.Environment, BuildEnvironment: command.BuildEnvironment,
		PreviousRunClean: command.PreviousRunClean, Successor: command.Successor, Settled: command.MayStart && folders.Settled && ctx.Err() == nil})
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
	return &LaunchResult{Outcome: ran(run), Run: run, Folders: &folders}, nil
}

// overtake leaves the connector of the launch to the owner where his start comes
// while the folders are looked at: it may be refused over the authority that this
// holds, before it says so itself.
func (s *Capability) overtake() {
	s.mu.lock()
	looks := s.looks
	s.mu.unlock()
	if looks {
		s.deps.Resume.Supersede()
	}
}

// launched ends the launch whose start waited, once Farol no longer means to give
// the connection back: it was started, or the owner or a check ended it.
func (s *Capability) launched() {
	s.mu.lock()
	s.launching = false
	s.mu.unlock()
	s.deps.Starts.Launched()
}

func ran(run string) connection.Outcome {
	if run == runUnknown {
		return connection.Outcome{Status: Unknown, Code: string(domain.ErrConnectorUnknown)}
	}
	return connection.Outcome{Status: Done}
}
