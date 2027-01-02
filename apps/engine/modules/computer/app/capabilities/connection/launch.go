package connection

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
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
	Environment      string
	BuildEnvironment string
	PreviousRunClean bool
	MayStart         bool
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
func (s *Capability) Launch(ctx context.Context, cmd LaunchCommand) (*LaunchResult, error) {
	if s.deps.Desktop.Facts().Closed {
		return &LaunchResult{Outcome: connection.Refused(domain.ErrConnectorAuthority)}, nil
	}
	s.mu.Lock()
	repeated := s.spent
	s.spent, s.looks = true, s.looks || !repeated
	s.mu.Unlock()
	if repeated {
		return &LaunchResult{
			Outcome: ran(runSkipped),
			Run:     runSkipped,
		}, nil
	}
	folders := s.deps.Folders.Withdraw(ctx)
	closed := s.deps.Desktop.Facts().Closed
	s.mu.Lock()
	s.spent, s.looks = !closed, false
	s.mu.Unlock()
	if closed {
		return &LaunchResult{
			Outcome: connection.Refused(domain.ErrConnectorAuthority),
			Folders: &folders,
		}, nil
	}
	s.deps.Starts.Inherit(capabilityport.InheritParams{
		Restarts:  cmd.Restarts,
		Successor: cmd.Successor,
	})
	// Nothing is started for a caller that left meanwhile.
	run, err := s.deps.Resume.Launch(ctx, capabilityport.ConnectionLaunch{
		Environment:      cmd.Environment,
		BuildEnvironment: cmd.BuildEnvironment,
		PreviousRunClean: cmd.PreviousRunClean,
		Successor:        cmd.Successor,
		Settled:          cmd.MayStart && folders.Settled && ctx.Err() == nil,
	})
	if err != nil {
		return nil, err
	}
	// A start that waits for something busy, or for a folder that is checked
	// again, is still the launch's own.
	view := s.deps.Resume.View(context.WithoutCancel(ctx))
	if run == runWaiting || view.Restoring {
		s.mu.Lock()
		s.launching = true
		s.mu.Unlock()
	} else {
		s.deps.Starts.Launched()
	}
	s.takeWaited()
	s.move()
	return &LaunchResult{
		Outcome: ran(run),
		Run:     run,
		Folders: &folders,
	}, nil
}

// overtake leaves the connector of the launch to the owner where his start comes
// while the folders are looked at: it may be refused over the authority that this
// holds, before it says so itself.
func (s *Capability) overtake() {
	s.mu.Lock()
	looks := s.looks
	s.mu.Unlock()
	if looks {
		s.deps.Resume.Supersede()
	}
}

// launched ends the launch whose start waited, once Farol no longer means to give
// the connection back: it was started, or the owner or a check ended it.
func (s *Capability) launched() {
	s.mu.Lock()
	s.launching = false
	s.mu.Unlock()
	s.deps.Starts.Launched()
}

func ran(run string) connection.Outcome {
	if run == runUnknown {
		return connection.Outcome{
			Status: Unknown,
			Code:   string(domain.ErrConnectorUnknown),
		}
	}
	return connection.Outcome{Status: Done}
}
