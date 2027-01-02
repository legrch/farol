package resume

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// again is a run after the launch: only an owed start or a file mark gives it
// something to do. A start that is made or may have been is all of it.
func (s *Capability) again(stops uint64) outcome {
	if owed := s.owed; owed != nil {
		s.owed = nil
		s.disarm()
		if outcome := owed(); outcome != startRefused {
			return outcome
		}
	}
	if s.current() == nil {
		return skipped
	}
	return s.look(false, stops)
}

// look is one run: the step over the mark, then the resume. On the service's
// goroutine.
func (s *Capability) look(atLaunch bool, stops uint64) outcome {
	s.mu.Lock()
	launch := *s.launch
	s.mu.Unlock()
	marked := s.reverify()
	if marked.outcome != "" {
		return marked.outcome
	}
	// Only the launch goes on to the plain resume without a mark.
	idle, failed := skipped, verificationRefused
	var checked *connector.Checked
	if marked.passed {
		idle, failed = passed, checkFailed
		checked = &connector.Checked{Restore: marked.restore}
	} else if !atLaunch {
		return skipped
	}
	// Quit ends any run; the launch resume also needs
	// the settled folder check and the owner not having taken over.
	may := func() bool {
		if s.deps.Desktop.Facts().Closed {
			return false
		}
		s.mu.Lock()
		defer s.mu.Unlock()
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
		Environment:      launch.Environment,
		BuildEnvironment: launch.BuildEnvironment,
		PreviousRunClean: launch.PreviousRunClean,
		Successor:        launch.Successor,
		Checked:          checked,
	}, saved, s.deps.BuildID)
	// A write since the plan's document leaves nothing to check or start.
	if now := s.current(); !resumes || now == nil || now.Count("revision") != before.Count("revision") {
		return idle
	}
	s.restores(true, stops)
	for _, id := range order {
		answer := s.deps.Folders.Verify(s.ctx, capabilityport.ResumeVerification{WorkspaceID: id})
		if answer.Status == connector.RecordUnknown {
			// Whether it was recorded, the file says: it was where the file shows
			// exactly this check. It is not sent again.
			now := s.deps.Records.Reread(s.ctx)
			if now == nil || !settings.OwnRefresh(before, now, id, s.deps.BuildID) {
				return unknown
			}
			answer = capabilityport.ResumeAnswer{Status: connector.RecordDone}
		}
		if !succeeded(answer.Status, answer.Code) || !may() {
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
		return startRefused
	}
	return s.start(stops, atLaunch)
}

// start gives the connector back, unless an owner's Stop came after the run
// began or is not saved, or the owner took the connector over before the
// launch's start.
func (s *Capability) start(stops uint64, atLaunch bool) outcome {
	// No connector is started while nothing serves it.
	if s.deps.Records.Owed(s.ctx) {
		s.owe(stops, atLaunch)
		return waiting
	}
	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()
	s.mu.Lock()
	if s.closed || s.stopping > 0 || s.unsaved || s.stops != stops || atLaunch && s.superseded {
		s.mu.Unlock()
		return startRefused
	}
	end := s.begin(cancel)
	s.mu.Unlock()
	defer end()
	answer := s.deps.Connector.Start(ctx, capabilityport.ConnectionStart{Resume: true})
	switch {
	case succeeded(answer.Status, answer.Code):
		return started
	case answer.Status == connector.RecordUnknown:
		return unknown
	case s.held(answer):
		s.owe(stops, atLaunch)
		return waiting
	}
	return startRefused
}

// held says that the start was refused only for what holds the connector or the
// authority at this moment, a check or a change: nothing was sent, and no
// connector runs or starts.
func (s *Capability) held(answer capabilityport.ConnectionAnswer) bool {
	state := s.deps.Connector.State()
	return answer.Status == connector.RecordRefused &&
		(answer.Code == string(domain.ErrConnectorRunning) || answer.Code == string(domain.ErrConnectorAuthority) ||
			answer.Code == capabilityport.CodeStartLimit) &&
		!state.Running && !state.Starting && !state.Unresolved
}

// owe keeps the refused start for the next look, after the delay or a command.
// It stands while the document it was decided over does, no owner's Stop was
// taken and nothing closed. On the service's goroutine.
func (s *Capability) owe(stops uint64, atLaunch bool) {
	decided := s.current()
	s.owedStops = stops
	s.owed = func() outcome {
		if decided == nil || s.present(decided) == nil || s.deps.Desktop.Facts().Closed {
			return startRefused
		}
		return s.start(stops, atLaunch)
	}
}
