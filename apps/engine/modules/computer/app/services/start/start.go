package start

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// StartCommand starts the connector, or repairs it. Resume marks the automatic
// start of a launch. Held says that the caller holds the reservation and the
// slot already, as a key change does: the start takes neither and checks both.
// Withdraw does not find such a caller before it calls Start, so it passes a
// context which its own withdrawal cancels. Change is asked by the window's folder
// flow, which is Farol's: it is as any other start but for its row.
type StartCommand struct{ Repair, Resume, Held, Change bool }

// StartResult is its answer.
type StartResult struct{ Outcome }

// Start runs one start to its recorded end.
func (s *Service) Start(ctx context.Context, command StartCommand) (*StartResult, error) {
	// Registered before the reservation is asked: a Withdraw from here on
	// cancels this attempt, and its Settled waits for the attempt's end.
	run, done, begun := s.begin(ctx)
	if begun {
		defer done()
	}
	ended := s.row(ctx, command)
	if !begun {
		return &StartResult{ended(s.refused(ctx, connector.RefusedRunning), false)}, nil
	}
	outcome := s.admitted(ctx, run, command)
	outcome.Begun = run.nth
	if command.Resume {
		s.waits(run.nth, outcome.Code)
	}
	return &StartResult{ended(outcome, run.left)}, nil
}

// waits keeps the count of an attempt of Farol's own that only waited for an
// earlier client, for Waited to hand over.
func (s *Service) waits(nth uint64, code string) {
	if code != string(refusedEarlierClient) {
		return
	}
	s.mu.lock()
	defer s.mu.unlock()
	s.waited = nth
}

// WaitedCommand takes what an attempt of Farol's own left to settle.
type WaitedCommand struct{}

// WaitedResult is the Begun of a resume's start or a recovery that only waited
// for an earlier client, 0 where there was none since the last command.
type WaitedResult struct{ Begun uint64 }

// Waited hands it over once. Such an attempt answered nobody who could stop
// anything, and the Stop it is owed is another's.
func (s *Service) Waited(context.Context, WaitedCommand) (*WaitedResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	begun := s.waited
	s.waited = 0
	return &WaitedResult{Begun: begun}, nil
}

// admitted takes the reservation and the slot, unless the caller holds them,
// and runs the start under them.
func (s *Service) admitted(ctx context.Context, run *attempt, command StartCommand) Outcome {
	if !command.Held {
		if s.deps.Slot.Busy() {
			return s.refused(ctx, connector.RefusedRunning)
		}
		end, held := s.deps.Reservation.HoldStart(ctx)
		if !held {
			return s.refused(ctx, connector.RefusedAuthority)
		}
		defer end()
		release, claimed := s.deps.Slot.Claim()
		if !claimed {
			return s.refused(ctx, connector.RefusedRunning)
		}
		defer release()
	}
	return run.start(command.Repair, command.Resume)
}

// attempt is one start under way.
type attempt struct {
	s *Service
	// ctx ends with a withdrawal; kept does not, and is what every owner is
	// asked with.
	ctx, kept context.Context
	// seen orders this start against the lifecycle's Stops.
	seen capability.StartRevision
	// nth is the count of the starts begun, this one included.
	nth uint64
	// from and observed are a recovery's: the closed binding, and whether what
	// it saw still stands, which decides up to the launch.
	from     *connector.Binding
	observed func() bool
	// effected says that something was sent or written, sent that the tunnel
	// client may have been started.
	effected, sent bool
	// left says that the start was withdrawn after that: its row is a halt's.
	left bool
}

// recovered says that the observation of a recovery does not forbid going on.
// Once the client is started it decides nothing: nobody stops anything when it
// expires, so the start is one like any other.
func (a *attempt) recovered() bool {
	return a.from == nil || a.sent || a.observed != nil && a.observed()
}

// alive says that neither a Quit nor the end of the pipe to the desktop overtook
// the start. It is what the tunnel owner asks while it waits for the client:
// neither a cancellation nor an expiry is in it, so that what was dispatched is
// waited for and recorded.
func (a *attempt) alive() bool { return !a.s.deps.Desktop.Closed() && !a.s.unheard() }

// permitted is asked right before each effect.
func (a *attempt) permitted() bool { return a.ctx.Err() == nil && a.alive() && a.recovered() }

var errResourcesMoved = failure.New(failure.Refused, "CONNECTOR_EXECUTION_RESOURCES_UNCONFIRMED")

func question(yes func() bool) func(context.Context) error {
	return func(context.Context) error {
		if yes() {
			return nil
		}
		return failure.New(failure.Refused, "CONNECTOR_ADMISSION_WITHDRAWN")
	}
}

// end answers code: refused while nothing was sent or written, unknown after.
// The package comment names the one record that does not count (withdrawSaved).
func (a *attempt) end(code connector.Refusal) Outcome {
	status := Refused
	if a.effected {
		status = Unknown
	}
	return a.s.answer(a.kept, status, string(code))
}

func (a *attempt) unknown(code connector.Refusal) Outcome {
	a.effected = true
	return a.end(code)
}

// withdrawn ends a start that may not go on. It says nothing about the runtime:
// the Stop that withdrew it decides closure. A start that was sent is never
// told as one that may be repeated.
func (a *attempt) withdrawn() Outcome {
	if a.sent {
		a.left = true
		return a.unknown(connector.RefusedUnknown)
	}
	if !a.recovered() {
		return a.end(connector.RefusedAuthority)
	}
	return a.end(connector.RefusedStart)
}

// note marks a record that wrote, or may have.
func (a *attempt) note(recorded capability.Recorded) capability.Recorded {
	if recorded.Status != capability.RecordRefused {
		a.effected = true
	}
	return recorded
}

// failed answers a record's own refusal.
func (a *attempt) failed(recorded capability.Recorded) Outcome {
	if recorded.Status != capability.RecordRefused {
		a.effected = true
	}
	return a.end(connector.Refusal(recorded.Code))
}

// gone ends a start whose client is proven gone, with that recorded. It says so
// beside the status, which is unknown after what was written: nothing of this
// start is still open, and Connect may be pressed again.
func (a *attempt) gone(code connector.Refusal) Outcome {
	// Its session stays open over nothing: the next start ends it first.
	if binding, open := a.s.deps.Session.Binding(); open {
		a.s.spent = binding
	}
	answer := a.end(code)
	answer.Gone = true
	return answer
}

// unrecorded answers a record that could not be written after an effect:
// unknown over the latest settings, whatever refused it. A code of its own stays
// only where it already reads as unknown.
func (a *attempt) unrecorded(recorded capability.Recorded) Outcome {
	switch recorded.Code {
	case codeWrite, codeAppUnknown, string(connector.RefusedUnknown):
		return a.unknown(connector.Refusal(recorded.Code))
	}
	return a.unknown(connector.RefusedUnknown)
}

// record saves what became of the runtime. An unknown one that cannot be saved
// is kept in this process.
func (a *attempt) record(state connector.RuntimeState, generation string, computer uint64) capability.Recorded {
	recorded := a.note(a.s.deps.Records.Runtime(a.kept, connector.RuntimeObservation{
		State: state, RuntimeGeneration: generation, ComputerGeneration: computer, BuildID: a.s.deps.BuildID,
	}, a.s.deps.Now()))
	if state == connector.RuntimeUnknown && recorded.Status != capability.RecordDone {
		a.s.lose()
	}
	return recorded
}

// code is the machine code of a port's failure.
func code(err error) string {
	var classified interface{ Code() string }
	if errors.As(err, &classified) {
		return classified.Code()
	}
	return err.Error()
}

// start is the admitted sequence. The order is the contract.
func (a *attempt) start(repair, resume bool) Outcome {
	s, deps := a.s, a.s.deps
	if !a.recovered() || !deps.Slot.Claimed() || !deps.Reservation.Held(a.kept) {
		return a.end(connector.RefusedAuthority)
	}
	if deps.Desktop.Closed() {
		return a.end(connector.RefusedStart)
	}
	// An original stop can be pending before any record of a change: no start
	// crosses it.
	stops, err := deps.Stops.Status(a.kept)
	if err != nil || stops.Pending() {
		// The reservation is held, so no change is under way that would finish a
		// pending one: the owner is told what does.
		if stops.Pending() && !resume && a.from == nil {
			return a.end(codeStopUnfinished)
		}
		return a.end(connector.RefusedAuthority)
	}
	// Unfinished and not pending is released: it binds no owner. The change it
	// cut short was his, and whether the connector runs over what it left,
	// nothing but his own start decides.
	released := stops.Unfinished()
	if released && (resume || a.from != nil) {
		a.withdrawSaved()
		return a.end(connector.RefusedStopUnconfirmed)
	}
	if !a.permitted() {
		return a.withdrawn()
	}
	// The Stops are ordered from admission on: one asked from here on outranks the
	// preparation. A Stop that nobody confirmed restricts a new start; a repair
	// stops and confirms again. A recovery did both before its own stop.
	if a.from == nil {
		var err error
		if a.seen, err = deps.Lifecycle.Revision(a.kept); err != nil || !repair && !s.confirmed(a.kept) {
			return a.end(connector.RefusedStopUnconfirmed)
		}
	}
	held, _, _ := s.held(a.kept)
	refusal := connector.AdmitStart(held, connector.StartGate{
		OriginalStopClear: true, Unresolved: s.unresolved(), Withheld: deps.Records.Withheld(a.kept), Fence: deps.Desktop.Fence(),
		Running: deps.Tunnel.State().Running, Repair: repair,
	})
	if refusal != nil {
		return a.end(connector.Refusal(refusal.Error()))
	}
	// Asked before anything is stopped, so that the limit is a certain refusal:
	// also where a recovery already stopped what it lost, and recorded that.
	// The question may wait behind the session's work: a Stop ends the wait.
	reopens, reached := deps.Session.LimitReached(a.ctx)
	if !a.permitted() {
		return a.withdrawn()
	}
	if reached {
		answer := s.answer(a.kept, Refused, capability.CodeStartLimit)
		answer.RetryAt = reopens
		return answer
	}
	// The connector may be what ends the core each time. What the lost one ran
	// does not run any more, and only the owner starts it again.
	if resume && !s.succession() {
		a.withdrawSaved()
		return a.end(connector.RefusedRecovery)
	}
	// A repair ends what is there; so does a start over the session which one
	// with a client that is gone left open.
	binding, open := deps.Session.Binding()
	if spent := open && binding == s.spent; repair || spent {
		if !a.permitted() {
			return a.withdrawn()
		}
		ended := connector.EndedByChange
		if !repair {
			ended = connector.EndedByLoss
		}
		switch _, end := s.halt(a.ctx, ended, &a.seen); end {
		case haltConfirmed:
			a.effected = true
		case haltYielded:
			return a.withdrawn()
		default:
			return a.unknown(end.unconfirmed())
		}
	}
	// A drained runtime holds no live proof, and it is what a start that is
	// refused below still owes: an automatic start leaves it saved.
	held, _, shown := s.held(a.kept)
	if owed := !repair && shown && connector.Drained(held); (repair || resume) && !owed {
		if !a.permitted() {
			return a.withdrawn()
		}
		recorded := a.note(deps.Records.Stopped(a.kept, connector.Stop{Purpose: connector.StopRequested}, deps.Now()))
		if recorded.Status != capability.RecordDone {
			// Only a repair has stopped something here.
			if repair {
				return a.unrecorded(recorded)
			}
			return a.failed(recorded)
		}
	}
	if !a.permitted() {
		return a.withdrawn()
	}
	if held, _, shown = s.held(a.kept); !shown {
		return a.end(codeUnavailable)
	}
	if err := connector.AdmitLaunch(held); err != nil {
		return a.end(connector.Refusal(err.Error()))
	}
	// The old owner is stopped above. The shipped client replaces a saved one
	// that differs without replaying anything.
	saved := held.Connector.TunnelClient
	var shipped *client.TunnelExecutable
	if deps.Shipped != nil {
		shipped = deps.Shipped()
	}
	if shipped != nil && (saved.ExecutablePath != shipped.Path || saved.ExecutableSHA256 != shipped.SHA256) {
		if answer, bound := a.rebind(*shipped); !bound {
			return answer
		}
		if !a.permitted() {
			return a.withdrawn()
		}
		if held, _, shown = s.held(a.kept); !shown || held.Connector.TunnelClient == nil {
			return a.end(codeUnavailable)
		}
	}
	if held.Connector.TunnelClient == nil || held.Connector.TunnelID == nil {
		return a.end(connector.RefusedConfigure)
	}
	outcome := a.launch(held, resume)
	if released && outcome.Status == Done {
		// A write that fails closes the store; the entry then stays.
		_ = deps.Stops.ForgetReleasedStop(a.kept)
	}
	return outcome
}

// withdrawSaved publishes the stop of a runtime that an earlier run saved as
// running, before an automatic start is refused for good: it does not run, and
// the window offers Connect only over a runtime that is not saved as ready. It
// is the publication every automatic start makes before it launches. A drained
// runtime already says that nothing runs, and a write that does not land leaves
// the refusal as it is.
func (a *attempt) withdrawSaved() {
	deps := a.s.deps
	held, _, shown := a.s.held(a.kept)
	if !shown || connector.Drained(held) || deps.Tunnel.State().Running || !a.permitted() {
		return
	}
	deps.Records.Stopped(a.kept, connector.Stop{Purpose: connector.StopRequested}, deps.Now())
}

// rebind probes the shipped client and saves it as the choice.
func (a *attempt) rebind(shipped client.TunnelExecutable) (Outcome, bool) {
	deps := a.s.deps
	// The probe only asks the client what it is: a withdrawal ends it.
	probed, err := deps.Tunnel.Probe(a.ctx, client.TunnelSelection{Path: shipped.Path, Expected: &shipped})
	if err != nil {
		if !a.permitted() {
			return a.withdrawn(), false
		}
		switch refusal := code(err); refusal {
		case string(connector.RefusedClientStale), "TUNNEL_CLIENT_SELECTION_INVALID",
			string(connector.RefusedClientUnsafe), "TUNNEL_CLIENT_INCOMPATIBLE":
			return a.end(connector.Refusal(refusal)), false
		}
		return a.end("TUNNEL_CLIENT_PROBE_FAILED"), false
	}
	if deps.Tunnel.State().Running {
		return a.end(codeStopRequired), false
	}
	if !a.permitted() {
		return a.withdrawn(), false
	}
	recorded := a.note(deps.Records.Client(a.kept, connector.ClientSelection{
		ExecutablePath: probed.Executable.Path, ExecutableSHA256: probed.Executable.SHA256,
		Version: probed.Version, Protocol: "openai-tunnel-client/v1",
	}, deps.Now()))
	if recorded.Status != capability.RecordDone {
		return a.failed(recorded), false
	}
	return Outcome{}, true
}

// launch verifies the selection, names the key and opens the session.
func (a *attempt) launch(held connector.Settings, resume bool) Outcome {
	deps := a.s.deps
	selected := client.TunnelExecutable{
		Path: held.Connector.TunnelClient.ExecutablePath, SHA256: held.Connector.TunnelClient.ExecutableSHA256,
	}
	// Settings pin the bytes, not only the path.
	if err := deps.Tunnel.Verify(a.kept, selected); err != nil {
		refusal := connector.ClassifyStart(connector.StartFault{Stage: connector.StageVerify, Code: code(err)}).Refusal
		if resume {
			if !a.permitted() {
				return a.withdrawn()
			}
			recorded := a.note(deps.Records.Stopped(a.kept,
				connector.Stop{Refusal: refusal, Purpose: connector.StopRequested}, deps.Now()))
			if recorded.Status != capability.RecordDone {
				return a.failed(recorded)
			}
		}
		return a.end(refusal)
	}
	if !a.permitted() {
		return a.withdrawn()
	}
	reference, stored, err := deps.Keys.Reference(a.kept)
	if err != nil || !stored {
		fault := connector.StartFault{Stage: connector.StageCredential}
		if err == nil {
			fault.Code = "CONNECTOR_CREDENTIAL_MISSING"
		}
		outcome := connector.ClassifyStart(fault)
		if outcome.Credential == connector.CredentialMissing {
			if !a.permitted() {
				return a.withdrawn()
			}
			// The start is refused whether or not the absence can be noted.
			a.note(deps.Records.CredentialMissing(a.kept))
		}
		return a.end(outcome.Refusal)
	}
	if !a.permitted() {
		return a.withdrawn()
	}
	return a.open(held, selected, reference)
}

// open opens the session under a new runtime and challenge and prepares the
// lifecycle for its launch contract.
func (a *attempt) open(held connector.Settings, selected client.TunnelExecutable, reference string) Outcome {
	deps := a.s.deps
	runtimeID, challenge := deps.NewID(), deps.NewID()
	sum := sha256.Sum256([]byte(challenge))
	challengeSum := hex.EncodeToString(sum[:])
	a.effected = true
	if err := deps.Receipts.Clear(a.kept); err != nil {
		return a.end(connector.RefusedStart)
	}
	if !a.permitted() {
		return a.withdrawn()
	}
	digest, err := connector.Intent{
		BuildID: deps.BuildID, RuntimeID: runtimeID, ComputerGeneration: held.Computer.Generation,
		ConnectorGeneration: held.Connector.Generation, ChallengeSHA256: challengeSum,
	}.Digest()
	if err != nil {
		return a.end(connector.RefusedStart)
	}
	request := capability.OpenRequest{
		RequestID: deps.NewID(), OperationID: deps.NewID(), RuntimeID: runtimeID,
		ComputerGeneration: held.Computer.Generation, ConnectorGeneration: held.Connector.Generation,
		IntentDigest: digest, ChallengeSHA256: challengeSum, RecoveryFrom: a.from,
	}
	opened, err := deps.Session.Open(a.kept, request)
	// A session without its launch contract may be published.
	if err == nil && (opened.LaunchFile == "" || opened.LaunchSHA256 == "") {
		err = &connector.OpenError{Unknown: true}
	}
	if err != nil {
		return a.unopened(err, request)
	}
	if !a.permitted() {
		return a.withdrawn()
	}
	if err := deps.Lifecycle.Prepare(a.kept, opened.LaunchSHA256, a.seen); err != nil {
		// The Stop which withdrew this start outranks its preparation.
		if !a.permitted() {
			return a.withdrawn()
		}
		return a.end(connector.ClassifyStart(connector.StartFault{Stage: connector.StageOpen, Code: code(err)}).Refusal)
	}
	return a.tunnel(held, selected, reference, opened, challenge)
}

// unopened classifies the end of an open. An unknown one keeps its identities as
// the sticky runtime generation, and is never opened again.
func (a *attempt) unopened(err error, request capability.OpenRequest) Outcome {
	var failed *connector.OpenError
	if !errors.As(err, &failed) {
		failed = &connector.OpenError{Unknown: true}
	}
	outcome := connector.ClassifyStart(failed.Fault())
	if outcome.Runtime == connector.RuntimeUnknown {
		a.record(outcome.Runtime, connector.LostOpenGeneration(request.RequestID, request.OperationID),
			request.ComputerGeneration)
	}
	answer := a.end(outcome.Refusal)
	if failed.Unknown || failed.Classified {
		answer.Attempt = &Attempt{RequestID: request.RequestID, OperationID: request.OperationID, Unknown: failed.Unknown}
	}
	return answer
}

// tunnel configures, checks and starts the client, and records the runtime and
// its challenge. A step that a withdrawal refused says nothing about the
// runtime.
func (a *attempt) tunnel(held connector.Settings, selected client.TunnelExecutable, reference string, opened capability.Opened, challenge string) Outcome {
	s, deps := a.s, a.s.deps
	computer, generation := held.Computer.Generation, held.Connector.Generation
	phase := func(name string) string {
		return connector.Attempt{
			ConnectorGeneration: generation, ComputerGeneration: computer, BuildID: deps.BuildID,
			LaunchContractSHA256: opened.LaunchSHA256, Phase: name,
		}.Generation()
	}
	// unreachable records a step that failed in a known way.
	unreachable := func(name string, refusal connector.Refusal) Outcome {
		// A step that a withdrawal overtook and that did nothing says nothing
		// about the runtime.
		if !a.permitted() {
			return a.withdrawn()
		}
		if recorded := a.record(connector.RuntimeUnreachable, phase(name), computer); recorded.Status != capability.RecordDone {
			return a.unrecorded(recorded)
		}
		return a.gone(refusal)
	}
	if !a.permitted() {
		return a.withdrawn()
	}
	// Reading what the client runs has no effect and may read a whole app
	// image: a withdrawal ends it.
	mcp, err := deps.Desktop.Resources(a.ctx)
	if err != nil {
		return unreachable("configure", connector.RefusedConfigure)
	}
	if !a.permitted() {
		return a.withdrawn()
	}
	mcp.LaunchContract = opened.LaunchFile
	if err := deps.Tunnel.Configure(a.kept, client.TunnelConfiguration{
		Executable: selected, TunnelID: *held.Connector.TunnelID, CredentialReference: reference, MCP: mcp,
		Check: question(a.permitted), Confirm: question(a.permitted),
	}); err != nil {
		if failure.Of(err) == failure.Unknown {
			// The effect is unknown whether or not it can be recorded.
			a.record(connector.RuntimeUnknown, phase("configure"), computer)
			return a.unknown(connector.RefusedUnknown)
		}
		// A refused step wrote nothing: it is recorded whatever refused it,
		// which withdraws the live proof.
		return unreachable("configure", connector.RefusedConfigure)
	}
	if !a.permitted() {
		return a.withdrawn()
	}
	// The doctor only reads: a withdrawal ends it.
	if err := deps.Tunnel.Doctor(a.ctx, client.TunnelDoctor{Executable: selected, Check: question(a.permitted)}); err != nil {
		// The doctor only reads, so a lost answer of it leaves no effect to keep
		// as unknown: it is unreachable too.
		return unreachable("doctor", connector.RefusedDoctor)
	}
	// Nothing is launched once the drain of a Quit or a Stop began.
	if !a.permitted() {
		return a.withdrawn()
	}
	s.sending()
	// The tunnel may wait for an earlier client first: what the client was
	// configured to run is then read again, and has to be where it was.
	recheck := func(context.Context) error {
		now, err := deps.Desktop.Resources(a.ctx)
		now.LaunchContract = mcp.LaunchContract
		if err == nil && now != mcp {
			return errResourcesMoved
		}
		return err
	}
	started, err := deps.Tunnel.Start(a.kept, client.TunnelStart{
		Executable: selected, ConnectorGeneration: generation, ComputerGeneration: computer,
		BuildID: deps.BuildID, LaunchContractSHA256: opened.LaunchSHA256,
		// Confirm is the last question before the one attempt, so it hears a
		// cancellation and an expiry; Check is asked during the wait too.
		Check: question(a.alive), Wait: question(a.permitted), Recheck: recheck, Confirm: question(a.permitted),
	})
	a.sent = err == nil || failure.Of(err) == failure.Unknown
	// A withdrawn start that did not end ready records nothing, however its end
	// was told: the Stop that withdrew the start decides closure. The tunnel
	// owner holds what it spawned until the process ends, when the anchor ends
	// its group, and an unconfirmed Stop stays in the lifecycle's record.
	ready := err == nil && started != nil && started.Outcome == client.TunnelReady
	if !ready && !a.permitted() {
		return a.withdrawn()
	}
	if err != nil && !a.sent {
		return unreachable("start", connector.RefusedStart)
	}
	if err != nil || started == nil {
		running := deps.Tunnel.State().RuntimeGeneration
		if running == "" {
			running = phase("start")
		}
		started = &client.TunnelStarted{Outcome: client.TunnelUnknown, RuntimeGeneration: running}
	}
	outcome := connector.ClassifyStart(connector.StartFault{
		Stage: connector.StageObserved, Observed: connector.RuntimeState(started.Outcome),
	})
	recorded := a.record(outcome.Runtime, started.RuntimeGeneration, computer)
	if outcome.Runtime == connector.RuntimeUnknown {
		if earlierClient(err) {
			return a.unknown(refusedEarlierClient)
		}
		return a.unknown(connector.RefusedUnknown)
	}
	if recorded.Status != capability.RecordDone {
		return a.unrecorded(recorded)
	}
	// A refusal of an observed client is of one that ended: its owner tells
	// unreachable only with the end of its group proven.
	if outcome.Refusal != "" {
		return a.gone(outcome.Refusal)
	}
	// The result above is kept, but a withdrawn start publishes no challenge.
	if !a.permitted() {
		return a.withdrawn()
	}
	challenged := a.note(deps.Records.Challenge(a.kept, connector.ChallengeRequest{
		Challenge: challenge, RuntimeGeneration: started.RuntimeGeneration,
		ComputerGeneration: computer, BuildID: deps.BuildID,
	}, deps.Now()))
	if challenged.Status != capability.RecordDone {
		switch _, end := s.halt(a.ctx, connector.EndedByLoss, &a.seen); end {
		case haltConfirmed:
		case haltYielded:
			return a.withdrawn()
		default:
			return a.unknown(end.unconfirmed())
		}
		withdrawn := a.note(deps.Records.Stopped(a.kept, connector.Stop{Purpose: connector.StopRequested}, deps.Now()))
		if withdrawn.Status != capability.RecordDone {
			return a.unrecorded(challenged)
		}
		return a.failed(challenged)
	}
	return a.keep(Evidence{RuntimeGeneration: started.RuntimeGeneration, ComputerGeneration: computer, BuildID: deps.BuildID})
}

// keep carries the owner's ChatGPT app choice into the restarted generation and
// answers the ready runtime.
func (a *attempt) keep(evidence Evidence) Outcome {
	s := a.s
	if held, _, shown := s.held(a.kept); shown {
		if selection := connector.RestartedApp(held); selection != nil {
			if !a.permitted() {
				return a.withdrawn()
			}
			if recorded := a.note(s.deps.Records.App(a.kept, *selection)); recorded.Status != capability.RecordDone {
				return a.unrecorded(recorded)
			}
		}
	}
	answer := s.answer(a.kept, Done, "")
	answer.Evidence = &evidence
	return answer
}
