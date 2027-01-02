package start

import (
	"context"
	"strconv"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
)

// recover proves the old connector closed, records it stopped at the expected
// revision and starts it from the old binding. observed says that the capture
// still stands. Only a sleep between the recorded stop and the next open asks
// resumed for a fresh observation; a nil answer ends the attempt. disposition is
// the closure's own word, empty where the session was not closed.
func (s *Capability) recover(
	ctx context.Context, original transport, observed func() bool, resumed func(context.Context) func() bool,
) (outcome capabilityport.ConnectionAnswer, disposition string) {
	if observed == nil {
		observed = func() bool { return true }
	}
	busy := func() (capabilityport.ConnectionAnswer, string) {
		return refused(domain.ErrConnectorAuthority), ""
	}
	// Registered before anything is asked, so that a withdraw from here on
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
	end := s.deps.Reservation.HoldStart(ctx)
	if end == nil {
		return busy()
	}
	defer end()
	release := s.deps.Slot.Claim()
	if release == nil {
		return busy()
	}
	defer release()
	s.recovery()
	outcome = run.recover(original, observed, resumed, &disposition)
	s.waits(run.nth, outcome.Code)
	return outcome, disposition
}

// transport is one admitted tunnel runtime as it was captured.
type transport struct {
	Binding             identity.Binding
	Revision            uint64
	ComputerGeneration  uint64
	ConnectorGeneration uint64
	RuntimeGeneration   string
}

// key correlates the one action a supervision takes on a runtime.
func (t transport) key() string {
	return t.Binding.ProfileID + "/" + t.Binding.BackendGeneration + "/" + t.Binding.RuntimeID + "/" + t.RuntimeGeneration
}

func (a *attempt) recover(original transport, observed func() bool, resumed func(context.Context) func() bool, disposition *string) capabilityport.ConnectionAnswer {
	s, deps := a.s, a.s.deps
	revision, stopped, current := original.Revision, false, observed
	holds := func() bool { return current() && s.current(a.kept, original, revision, stopped, true) }
	// A withdrawal before the stop leaves everything as it was.
	if a.ctx.Err() != nil || !holds() {
		return a.end(domain.ErrConnectorAuthority)
	}
	var err error
	if a.seen, err = deps.Lifecycle.Revision(a.kept); err != nil || !s.confirmed(a.kept) {
		return a.end(domain.ErrConnectorStopUnconfirmed)
	}
	if a.ctx.Err() != nil || !holds() {
		return a.end(domain.ErrConnectorAuthority)
	}
	// The lifecycle, the tunnel and exactly this session must acknowledge the
	// stop: a close that did nothing is no evidence.
	closure, end := s.turned(a.ctx, order{
		ended:  connector.EndedByLoss,
		source: logFarol,
	}, &a.seen)
	if end == haltYielded {
		return a.end(domain.ErrConnectorAuthority)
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
	if deps.Desktop.Facts().Closed || !shown || held.Revision != revision ||
		held.Computer.Generation != original.ComputerGeneration ||
		held.Connector.Generation != original.ConnectorGeneration {
		return a.end(domain.ErrConnectorAuthority)
	}
	recorded := a.note(deps.Records.Record(a.kept, request.Stopped(connector.Stop{
		Purpose:  connector.StopRequested,
		Revision: &revision,
	}, deps.Now())))
	if recorded.Status != connector.RecordDone {
		return a.failed(recorded)
	}
	if recorded.Document == nil {
		return a.unknown(codeWrite)
	}
	revision, stopped = recorded.Document.Count("revision"), true
	if !s.current(a.kept, original, revision, stopped, true) {
		return a.end(domain.ErrConnectorAuthority)
	}
	if err := connector.RecoveryRefusal(closure.Recovery); err != nil {
		return a.end(domain.ConnectorRefusal(err.Error()))
	}
	if !current() {
		// Only sleep pauses here: the stop is known and nothing new was sent.
		var next func() bool
		if resumed != nil {
			next = resumed(a.ctx)
		}
		if next == nil {
			return a.end(domain.ErrConnectorAuthority)
		}
		current = next
	}
	if !holds() {
		return a.end(domain.ErrConnectorAuthority)
	}
	// The stop above is known. Only the owner starts a connector that keeps
	// being lost.
	if !s.restart() {
		return a.end(domain.ErrConnectorRecovery)
	}
	a.from, a.observed = &original.Binding, current
	return a.start(connector.RecoverAfterLoss)
}

// steady is the document over which a transport may be supervised: nothing
// closed or changing, nothing of unknown outcome, a saved key and a held fence.
func (s *Capability) steady(ctx context.Context) (connector.Settings, *document.Object, bool) {
	desktop := s.deps.Desktop
	if desktop.Facts().Closed || desktop.Facts().Configuring || s.unresolved() {
		return connector.Settings{}, nil, false
	}
	held, shown, known := s.held(ctx)
	if !known || shown.Get("computer.pendingEdit") != nil || shown.Flag("setup.computer.outcomeUnknown") ||
		held.Uncertain() || held.Connector.Credential != connector.CredentialStored ||
		connector.AdmitStart(connector.Settings{}, connector.StartGate{
			OriginalStopClear: true,
			Fence:             s.deps.Recovery.Fence(),
		}) != nil {
		return connector.Settings{}, nil, false
	}
	return held, shown, true
}

// ready reports the saved runtime of this build and of the present generations.
func (s *Capability) ready(held connector.Settings) bool {
	runtime := held.Connector.Runtime
	return runtime != nil && runtime.State != connector.RuntimeUnknown && runtime.BuildID == s.deps.BuildID &&
		runtime.ComputerGeneration == held.Computer.Generation &&
		runtime.ConnectorGeneration == held.Connector.Generation
}

// capture is the transport to supervise, false where nothing may be.
func (s *Capability) capture(ctx context.Context) (transport, bool) {
	if s.deps.Slot.Busy() || s.starting() || s.deps.Reservation.Held(ctx) {
		return transport{}, false
	}
	held, _, steady := s.steady(ctx)
	binding := s.deps.Session.Binding()
	if !steady || binding == nil || !s.ready(held) || binding.BuildID != s.deps.BuildID ||
		binding.ConnectorGeneration != strconv.FormatUint(held.Connector.Generation, 10) {
		return transport{}, false
	}
	return transport{
		Binding:             *binding,
		Revision:            held.Revision,
		ComputerGeneration:  held.Computer.Generation,
		ConnectorGeneration: held.Connector.Generation,
		RuntimeGeneration:   held.Connector.Runtime.RuntimeGeneration,
	}, true
}

// free reports that nobody holds the reservation or the slot.
func (s *Capability) free(ctx context.Context) bool {
	return !s.deps.Slot.Busy() && !s.deps.Reservation.Held(ctx)
}

// current reports that the captured transport still stands. Admitted is asked
// by the holder of the reservation and the slot, and anybody else requires both
// free and nothing under way.
func (s *Capability) current(ctx context.Context, original transport, revision uint64, stopped, admitted bool) bool {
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
func (s *Capability) stands(ctx context.Context, original transport, revision uint64, stopped bool) bool {
	held, _, steady := s.steady(ctx)
	if !steady || held.Revision != revision || held.Computer.Generation != original.ComputerGeneration ||
		held.Connector.Generation != original.ConnectorGeneration {
		return false
	}
	binding := s.deps.Session.Binding()
	if stopped {
		return held.Connector.Runtime == nil && binding == nil
	}
	return s.ready(held) && held.Connector.Runtime.RuntimeGeneration == original.RuntimeGeneration &&
		binding != nil && *binding == original.Binding
}

func (s *Capability) restart() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	allowed := s.supervision.Restart(s.deps.Now())
	s.gaveUp = !allowed
	return allowed
}

// succession counts an automatic start made in the place of one that a lost core
// ran, once; false where it may not be made.
func (s *Capability) succession() bool {
	s.mu.Lock()
	succeeds := s.succeeds
	s.succeeds = false
	s.mu.Unlock()
	return !succeeds || s.restart()
}
