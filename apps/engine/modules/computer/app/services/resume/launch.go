package resume

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// LaunchCommand is what the desktop knows about the run that is starting.
type LaunchCommand struct {
	Environment, BuildEnvironment string
	PreviousRunClean              bool
	// Settled: the check of the approved folders ended. Without it the connection
	// of an earlier run is not given back, now or by a later look at a file mark,
	// though the mark is still settled.
	Settled bool
	// Successor: this core takes the place of one whose end the desktop saw.
	Successor bool
}

// LaunchResult is what the launch resume came to.
type LaunchResult struct{ Outcome Outcome }

// Launch resumes the saved connection, once: a second call does nothing. It
// comes last in startup.
func (s *Service) Launch(ctx context.Context, command LaunchCommand) (*LaunchResult, error) {
	s.mu.lock()
	var turn *run
	if s.launch == nil {
		// Over folders nobody settled there is nothing of an earlier run to give
		// back. What this engine itself stops for a check it still owes.
		if !command.Settled {
			command.PreviousRunClean, command.Successor = false, false
		}
		s.launch = &command
		turn = s.enqueue(func(stops uint64) Outcome { return s.look(true, stops) })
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
	s.observing = s.enqueue(func(stops uint64) Outcome {
		s.mu.lock()
		s.observing = false
		s.mu.unlock()
		return s.again(stops)
	}) != nil
}

// again is a run after the launch: only an owed start or a file mark gives it
// something to do. A start that is made or may have been is all of it.
func (s *Service) again(stops uint64) Outcome {
	if owed := s.owed; owed != nil {
		s.owed = nil
		s.disarm()
		if outcome := owed(); outcome != StartRefused {
			return outcome
		}
	}
	if s.current() == nil {
		return Skipped
	}
	return s.look(false, stops)
}

// look is one run: the step over the mark, then the resume. On the service's
// goroutine.
func (s *Service) look(atLaunch bool, stops uint64) Outcome {
	s.mu.lock()
	launch := *s.launch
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
		PreviousRunClean: launch.PreviousRunClean, Successor: launch.Successor, Checked: checked,
	}, saved, s.deps.BuildID)
	// A write since the plan's document leaves nothing to check or start.
	if now := s.current(); !resumes || now == nil || now.Count("revision") != before.Count("revision") {
		return idle
	}
	s.restores(true, stops)
	for _, id := range order {
		answer := s.deps.Folders.Verify(s.ctx, capability.ResumeVerification{WorkspaceID: id})
		if answer.Status == capability.RecordUnknown {
			// Whether it was recorded, the file says: it was where the file shows
			// exactly this check. It is not sent again.
			now := s.deps.Records.Reread(s.ctx)
			if now == nil || !settings.OwnRefresh(before, now, id, s.deps.BuildID) {
				return Unknown
			}
			answer = capability.ResumeAnswer{Status: capability.RecordDone}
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
