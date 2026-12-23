package resume

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/modules/computer/domain/settings"
)

// LaunchCommand is what the desktop knows about the run that is starting.
type LaunchCommand struct {
	Environment, BuildEnvironment string
	PreviousRunClean              bool
	// Settled: the check of the approved folders ended. Without it nothing is
	// resumed, though a file mark is still settled.
	Settled bool
}

// LaunchResult is what the launch resume came to.
type LaunchResult struct{ Outcome Outcome }

// Launch resumes the saved connection, once: a second call does nothing. It
// comes last in startup.
func (s *Service) Launch(ctx context.Context, command LaunchCommand) (*LaunchResult, error) {
	s.mu.lock()
	var turn *run
	if s.launch == nil {
		s.launch = &command
		turn = s.enqueue(func() Outcome { return s.look(true) })
	}
	s.mu.unlock()
	outcome, err := await(ctx, turn)
	if err != nil {
		return nil, err
	}
	return &LaunchResult{outcome}, nil
}

// AnsweredCommand says that a product command was answered.
type AnsweredCommand struct{}

// AnsweredResult is its answer.
type AnsweredResult struct{}

// Answered looks again after a command, which may have left a file mark or
// ended one. It does not wait, and before the launch it does nothing: the
// launch looks itself.
func (s *Service) Answered(context.Context, AnsweredCommand) (*AnsweredResult, error) {
	s.observe()
	return &AnsweredResult{}, nil
}

// observe queues one look, unless one already waits.
func (s *Service) observe() {
	s.mu.lock()
	defer s.mu.unlock()
	if s.launch == nil || s.observing {
		return
	}
	s.observing = s.enqueue(func() Outcome {
		s.mu.lock()
		s.observing = false
		s.mu.unlock()
		return s.again()
	}) != nil
}

// again is a run after the launch: only a file mark gives it something to do.
func (s *Service) again() Outcome {
	if s.current() == nil {
		return Skipped
	}
	return s.look(false)
}

// look is one run: the step over the mark, then the resume. On the service's
// goroutine.
func (s *Service) look(atLaunch bool) Outcome {
	// A Stop taken from here on refuses this run's start.
	s.mu.lock()
	stops, launch := s.stops, *s.launch
	s.mu.unlock()
	marked := s.reverify()
	if marked.outcome != "" {
		return marked.outcome
	}
	// Only the launch goes on to the plain resume without a mark.
	idle, failed := Skipped, VerificationRefused
	var checked *connector.Checked
	if marked.passed {
		idle, failed = Passed, CheckFailed
		checked = &connector.Checked{Restore: marked.restore}
	} else if !atLaunch {
		return Skipped
	}
	// Quit and an installed update end any run; the launch resume also needs
	// the settled folder check and the owner not having taken over.
	may := func() bool {
		if s.deps.Desktop.Facts().Closed {
			return false
		}
		s.mu.lock()
		defer s.mu.unlock()
		return !s.closed && (!atLaunch || launch.Settled && !s.superseded)
	}
	before := s.current()
	if !may() || before == nil {
		return idle
	}
	saved, err := settings.Restorable(before)
	if err != nil {
		return idle
	}
	order, resumes := connector.Plan(connector.Launch{
		Environment: launch.Environment, BuildEnvironment: launch.BuildEnvironment,
		PreviousRunClean: launch.PreviousRunClean, Checked: checked,
	}, saved, s.deps.BuildID)
	// A write since the plan's document leaves nothing to check or start.
	if now := s.current(); !resumes || now == nil || now.Count("revision") != before.Count("revision") {
		return idle
	}
	for _, id := range order {
		answer := s.deps.Folders.Verify(s.ctx, capability.ResumeVerification{WorkspaceID: id})
		if answer.Status == capability.RecordUnknown {
			return Unknown
		}
		if !succeeded(answer) || !may() {
			return failed
		}
		// Any write beside the check's own wins over the resume.
		after := s.current()
		if after == nil || !settings.OwnRefresh(before, after, id, s.deps.BuildID) {
			return failed
		}
		before = after
	}
	if !may() {
		return StartRefused
	}
	return s.start(stops, atLaunch)
}
