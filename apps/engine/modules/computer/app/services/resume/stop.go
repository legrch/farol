package resume

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// part is the drain or start of the run under way: the only thing an owner's
// Stop waits for.
type part struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// begin opens the part and answers its end. The caller holds mu.
func (s *Service) begin(cancel context.CancelFunc) func() {
	opened := &part{cancel: cancel, done: make(chan struct{})}
	s.part = opened
	return func() {
		s.mu.lock()
		s.part = nil
		s.mu.unlock()
		close(opened.done)
	}
}

// start gives the connector back, unless an owner's Stop came after the run
// began or is not saved, or the owner took the connector over before the
// launch's start.
func (s *Service) start(stops uint64, atLaunch bool) Outcome {
	// No connector is started while nothing serves it.
	if s.deps.Records.Owed(s.ctx) {
		s.owe(stops, atLaunch)
		return Waiting
	}
	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()
	s.mu.lock()
	if s.closed || s.stopping > 0 || s.unsaved || s.stops != stops || atLaunch && s.superseded {
		s.mu.unlock()
		return StartRefused
	}
	end := s.begin(cancel)
	s.mu.unlock()
	defer end()
	answer := s.deps.Connector.Start(ctx, false, true)
	switch {
	case succeeded(answer):
		return Started
	case answer.Status == capability.RecordUnknown:
		return Unknown
	case s.held(answer):
		s.owe(stops, atLaunch)
		return Waiting
	}
	return StartRefused
}

// held says that the start was refused only for what holds the connector or the
// authority at this moment, a check, a change or an Agent: nothing was sent, and
// no connector runs or starts.
func (s *Service) held(answer capability.ResumeAnswer) bool {
	state := s.deps.Connector.State()
	return answer.Status == capability.RecordRefused &&
		(answer.Code == string(connector.RefusedRunning) || answer.Code == string(connector.RefusedAuthority) ||
			answer.Code == capability.CodeStartLimit) &&
		!state.Running && !state.Starting && !state.Unresolved
}

// owe keeps the refused start for the next look, after the delay or a command.
// It stands while the document it was decided over does, no owner's Stop was
// taken and nothing closed. On the service's goroutine.
func (s *Service) owe(stops uint64, atLaunch bool) {
	decided := s.current()
	s.owedStops = stops
	s.owed = func() Outcome {
		if decided == nil || s.present(decided) == nil || s.deps.Desktop.Facts().Closed {
			return StartRefused
		}
		return s.start(stops, atLaunch)
	}
}

// StopCommand is the owner's Stop of the connector.
type StopCommand struct{}

// StopResult is its answer.
type StopResult struct{}

// Stop takes the owner's Stop at once: it cancels the start of the run under
// way and returns when that drain or start has ended. No run that had begun
// starts anything afterwards. The caller then runs the ordinary Stop, and calls
// Stopped once it was answered, also where this returned an error.
func (s *Service) Stop(ctx context.Context, _ StopCommand) (*StopResult, error) {
	s.mu.lock()
	s.stopping++
	s.stops++
	s.superseded = true
	under := s.part
	s.mu.unlock()
	if under == nil {
		return &StopResult{}, nil
	}
	under.cancel()
	select {
	case <-under.done:
		return &StopResult{}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// StoppedCommand says that the ordinary Stop was answered, and whether the
// settings took it where it was the owner's.
type StoppedCommand struct{ Record capability.StopRecord }

// StoppedResult is its answer.
type StoppedResult struct{}

// Stopped ends one Stop and looks again, as after any command. An owner's Stop
// that the settings did not take holds every start from here on.
func (s *Service) Stopped(_ context.Context, command StoppedCommand) (*StoppedResult, error) {
	s.mu.lock()
	s.stopping = max(s.stopping-1, 0)
	if command.Record != 0 {
		s.endedBy = byOwner
	}
	if command.Record == capability.StopSaved || command.Record == capability.StopUnsaved {
		s.unsaved = command.Record == capability.StopUnsaved
	}
	s.mu.unlock()
	s.observe()
	return &StoppedResult{}, nil
}

// SupersedeCommand says that the owner started, repaired or saved and connected
// the connector by hand.
type SupersedeCommand struct{}

// SupersedeResult is its answer.
type SupersedeResult struct{}

// Supersede leaves the connector to the owner: the launch resume starts
// nothing.
func (s *Service) Supersede(context.Context, SupersedeCommand) (*SupersedeResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	s.superseded = true
	return &SupersedeResult{}, nil
}

// StartedCommand says that a start of the owner's own was answered other than
// refused: it made a connection, or may have.
type StartedCommand struct{}

// StartedResult is its answer.
type StartedResult struct{}

// Started ends the hold of an owner's Stop that was not saved, and what is known
// of the connector before it. A Stop of the owner since that start ends ctx
// before it says Stopped, and then its word stands. An update's does not end it.
func (s *Service) Started(ctx context.Context, _ StartedCommand) (*StartedResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	if ctx.Err() == nil {
		s.unsaved, s.endedBy = false, 0
	}
	return &StartedResult{}, nil
}

// EndedCommand says that a stop for a change of the folders was confirmed. Live:
// it ended a connector that nobody had stopped.
type EndedCommand struct{ Live bool }

// EndedResult is its answer.
type EndedResult struct{}

// Ended lets one start of the folder flow give the connector back, also one that
// this owner still meant to give back itself. Over a Stop of the owner it changes
// nothing.
func (s *Service) Ended(_ context.Context, command EndedCommand) (*EndedResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	if s.endedBy != byOwner && (command.Live || s.intends()) {
		s.endedBy = byChange
	}
	return &EndedResult{}, nil
}

// GivesBackCommand asks for one start of the folder flow.
type GivesBackCommand struct{}

// GivesBackResult is its answer. Refusal is empty where that start may be made.
type GivesBackResult struct{ Refusal connector.Refusal }

// GivesBack admits one start for each live connector that a change ended. It is
// used up whatever the start comes to.
func (s *Service) GivesBack(context.Context, GivesBackCommand) (*GivesBackResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	switch {
	case s.endedBy == byOwner:
		return &GivesBackResult{connector.RefusedDisconnected}, nil
	case s.closed || s.stopping > 0 || s.endedBy != byChange:
		return &GivesBackResult{connector.RefusedStart}, nil
	}
	s.endedBy = 0
	return &GivesBackResult{}, nil
}
