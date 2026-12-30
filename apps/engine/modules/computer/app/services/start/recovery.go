package start

import (
	"context"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// RecoverCommand recovers the lost transport that was captured.
type RecoverCommand struct{ Original Transport }

// RecoverResult is its answer. Disposition is the closure's own word, empty
// where the session was not closed.
type RecoverResult struct {
	Outcome
	Disposition string
}

// Recover proves the old connector closed, records it stopped at the expected
// revision and starts it from the old binding.
func (r recovering) Recover(ctx context.Context, command RecoverCommand) (*RecoverResult, error) {
	s, original, observed := r.s, command.Original, r.observed
	if observed == nil {
		observed = func() bool { return true }
	}
	busy := func() (*RecoverResult, error) {
		return &RecoverResult{Outcome: s.refused(ctx, connector.RefusedAuthority)}, nil
	}
	// Registered before anything is asked, so that a Withdraw from here on
	// cancels this attempt. It is also the first look at whether one is under
	// way, so the look below does not see itself.
	run, done, begun := s.begin(ctx)
	if !begun {
		return busy()
	}
	defer done()
	if !observed() || !s.free(ctx) || !s.stands(ctx, original, original.Revision, false) {
		return busy()
	}
	end, held := s.deps.Reservation.HoldStart(ctx)
	if !held {
		return busy()
	}
	defer end()
	release, claimed := s.deps.Slot.Claim()
	if !claimed {
		return busy()
	}
	defer release()
	s.recovery()
	result := &RecoverResult{}
	result.Outcome = run.recover(original, observed, r.resumed, &result.Disposition)
	s.waits(run.nth, result.Code)
	return result, nil
}

// Transport is one admitted tunnel runtime as it was captured.
type Transport struct {
	Binding                                 wire.Binding
	Revision                                uint64
	ComputerGeneration, ConnectorGeneration uint64
	RuntimeGeneration                       string
}

// key correlates the one action a supervision takes on a runtime.
func (t Transport) key() string {
	return t.Binding.ProfileID + "/" + t.Binding.BackendGeneration + "/" + t.Binding.RuntimeID + "/" + t.RuntimeGeneration
}

// ForRecovery binds one observation and its possible successor to a recovery.
// A nil observation always stands. A nil resume function never resumes.
func ForRecovery(s *Service, observed func() bool, resumed func(context.Context) func() bool) recovering {
	return recovering{s: s, observed: observed, resumed: resumed}
}

type recovering struct {
	s        *Service
	observed func() bool
	// Only sleep between the recorded stop and the next open asks for a
	// fresh observation. A nil answer ends the attempt.
	resumed func(context.Context) func() bool
}

func (a *attempt) recover(original Transport, observed func() bool, resumed func(context.Context) func() bool, disposition *string) Outcome {
	s, deps := a.s, a.s.deps
	revision, stopped, current := original.Revision, false, observed
	holds := func() bool { return current() && s.current(a.kept, original, revision, stopped, true) }
	// A withdrawal before the stop leaves everything as it was.
	if a.ctx.Err() != nil || !holds() {
		return a.end(connector.RefusedAuthority)
	}
	var err error
	if a.seen, err = deps.Lifecycle.Revision(a.kept); err != nil || !s.confirmed(a.kept) {
		return a.end(connector.RefusedStopUnconfirmed)
	}
	if a.ctx.Err() != nil || !holds() {
		return a.end(connector.RefusedAuthority)
	}
	// The lifecycle, the tunnel and exactly this session must acknowledge the
	// stop: a close that did nothing is no evidence.
	closure, end := s.turned(a.ctx, order{ended: connector.EndedByLoss, source: capability.LogFarol}, &a.seen)
	if end == haltYielded {
		return a.end(connector.RefusedAuthority)
	}
	a.effected = true
	if end != haltConfirmed || !connector.Acknowledges(closure.Closed, closure.Binding, original.Binding) {
		if end == haltHeld {
			s.doubt(a.kept)
		}
		return a.unknown(end.unconfirmed())
	}
	*disposition = closure.Recovery
	// Sleep does not stop this record; any other change does.
	held, _, shown := s.held(a.kept)
	if deps.Desktop.Closed() || !shown || held.Revision != revision ||
		held.Computer.Generation != original.ComputerGeneration ||
		held.Connector.Generation != original.ConnectorGeneration {
		return a.end(connector.RefusedAuthority)
	}
	recorded := a.note(deps.Records.Stopped(a.kept,
		connector.Stop{Purpose: connector.StopRequested, Revision: &revision}, deps.Now()))
	if recorded.Status != connector.RecordDone {
		return a.failed(recorded)
	}
	if recorded.Document == nil {
		return a.unknown(codeWrite)
	}
	revision, stopped = recorded.Document.Count("revision"), true
	if !s.current(a.kept, original, revision, stopped, true) {
		return a.end(connector.RefusedAuthority)
	}
	if err := connector.RecoveryRefusal(closure.Recovery); err != nil {
		return a.end(connector.Refusal(err.Error()))
	}
	if !current() {
		// Only sleep pauses here: the stop is known and nothing new was sent.
		var next func() bool
		if resumed != nil {
			next = resumed(a.ctx)
		}
		if next == nil {
			return a.end(connector.RefusedAuthority)
		}
		current = next
	}
	if !holds() {
		return a.end(connector.RefusedAuthority)
	}
	// The stop above is known. Only the owner starts a connector that keeps
	// being lost.
	if !s.restart() {
		return a.end(connector.RefusedRecovery)
	}
	a.from, a.observed = &original.Binding, current
	return a.start(connector.RecoverAfterLoss)
}

// steady is the document over which a transport may be supervised: nothing
// closed or changing, nothing of unknown outcome, a saved key and a held fence.
func (s *Service) steady(ctx context.Context) (connector.Settings, *document.Object, bool) {
	desktop := s.deps.Desktop
	if desktop.Closed() || desktop.Configuring() || s.unresolved() {
		return connector.Settings{}, nil, false
	}
	held, shown, known := s.held(ctx)
	if !known || shown.Get("computer.pendingEdit") != nil || shown.Flag("setup.computer.outcomeUnknown") ||
		held.Uncertain() || held.Connector.Credential != connector.CredentialStored ||
		connector.AdmitStart(connector.Settings{}, connector.StartGate{OriginalStopClear: true, Fence: desktop.Fence()}) != nil {
		return connector.Settings{}, nil, false
	}
	return held, shown, true
}

// ready reports the saved runtime of this build and of the present generations.
func (s *Service) ready(held connector.Settings) bool {
	runtime := held.Connector.Runtime
	return runtime != nil && runtime.State != connector.RuntimeUnknown && runtime.BuildID == s.deps.BuildID &&
		runtime.ComputerGeneration == held.Computer.Generation &&
		runtime.ConnectorGeneration == held.Connector.Generation
}

// capture is the transport to supervise, false where nothing may be.
func (s *Service) capture(ctx context.Context) (Transport, bool) {
	if s.deps.Slot.Busy() || s.starting() || s.deps.Reservation.Held(ctx) {
		return Transport{}, false
	}
	held, _, steady := s.steady(ctx)
	binding, open := s.deps.Session.Binding()
	if !steady || !open || !s.ready(held) || binding.BuildID != s.deps.BuildID ||
		binding.ConnectorGeneration != strconv.FormatUint(held.Connector.Generation, 10) {
		return Transport{}, false
	}
	return Transport{Binding: binding, Revision: held.Revision, ComputerGeneration: held.Computer.Generation,
		ConnectorGeneration: held.Connector.Generation, RuntimeGeneration: held.Connector.Runtime.RuntimeGeneration}, true
}

// free reports that nobody holds the reservation or the slot.
func (s *Service) free(ctx context.Context) bool {
	return !s.deps.Slot.Busy() && !s.deps.Reservation.Held(ctx)
}

// current reports that the captured transport still stands. Admitted is asked
// by the holder of the reservation and the slot, and anybody else requires both
// free and nothing under way.
func (s *Service) current(ctx context.Context, original Transport, revision uint64, stopped, admitted bool) bool {
	if admitted {
		if !s.deps.Slot.Claimed() || !s.deps.Reservation.Stands(ctx) {
			return false
		}
	} else if s.starting() || !s.free(ctx) {
		return false
	}
	return s.stands(ctx, original, revision, stopped)
}

// stands reports that the captured transport is still what there is: running
// before its stop, stopped with no session after it.
func (s *Service) stands(ctx context.Context, original Transport, revision uint64, stopped bool) bool {
	held, _, steady := s.steady(ctx)
	if !steady || held.Revision != revision || held.Computer.Generation != original.ComputerGeneration ||
		held.Connector.Generation != original.ConnectorGeneration {
		return false
	}
	binding, open := s.deps.Session.Binding()
	if stopped {
		return held.Connector.Runtime == nil && !open
	}
	return s.ready(held) && held.Connector.Runtime.RuntimeGeneration == original.RuntimeGeneration &&
		open && binding == original.Binding
}
