package start

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	"github.com/legrch/farol/modules/computer/app/ports/client"
	connector "github.com/legrch/farol/modules/computer/domain/connector"
)

func run(t *testing.T, s *Service, command StartCommand) Outcome {
	t.Helper()
	result, err := s.Start(context.Background(), command)
	if err != nil {
		t.Fatal(err)
	}
	return result.Outcome
}

func TestAStartRunsInItsOrder(t *testing.T) {
	w, s := newWorld(t, "stopped")
	outcome := run(t, s, StartCommand{})
	want := []string{"original-stop", "verify", "key", "receipt-clear", "open", "prepare", "resources",
		"configure", "profile-write", "doctor", "resources", "start", "runtime:ready", "challenge"}
	if outcome.Status != Done || outcome.Evidence == nil || !slices.Equal(w.calls(), want) {
		t.Fatal(outcome.Status, outcome.Code, w.calls())
	}
	if w.reserved || w.claimed {
		t.Fatal("the start kept its reservation or slot")
	}
}

// A released Stop binds the owner's own start in nothing, and every other one
// entirely: nothing but his click connects over what it left.
func TestOnlyTheOwnersStartConnectsOverAReleasedStop(t *testing.T) {
	for name, command := range map[string]StartCommand{"a resume": {Resume: true}, "a resume that repairs": {Resume: true, Repair: true}} {
		w, s := newWorld(t, "stopped")
		w.answers["original-stop"] = "released"
		outcome := run(t, s, command)
		if outcome.Status != Refused || outcome.Code != string(connector.RefusedStopUnconfirmed) ||
			len(w.opened) != 0 || w.called("forget-stop") {
			t.Fatal(name, outcome.Status, outcome.Code, w.calls())
		}
	}
	w, s, original := lost(t)
	w.answers["original-stop"] = "released"
	recovered := recovery(t, s, RecoverCommand{Original: original})
	if recovered.Status == Done || recovered.Code != string(connector.RefusedStopUnconfirmed) || len(w.opened) != 0 || w.called("forget-stop") {
		t.Fatal(recovered.Status, recovered.Code, w.calls())
	}
	w, s = newWorld(t, "stopped")
	w.answers["original-stop"] = "released"
	if outcome := run(t, s, StartCommand{}); outcome.Status != Done || !w.called("forget-stop") {
		t.Fatal(outcome.Status, outcome.Code, w.calls())
	}
	w, s = newWorld(t, "stopped")
	if outcome := run(t, s, StartCommand{}); outcome.Status != Done || w.called("forget-stop") {
		t.Fatal("nothing was left, and something was given up", w.calls())
	}
	w, s = newWorld(t, "stopped")
	w.answers["original-stop"], w.answers["verify"] = "released", "fail"
	if outcome := run(t, s, StartCommand{}); outcome.Status == Done || w.called("forget-stop") {
		t.Fatal("a start that did not connect gave the entry up", w.calls())
	}
}

// What an earlier run saved as running does not run. An automatic start that is
// refused for good takes it back, so the owner is offered Connect and not told
// that he is connected; a write that fails changes nothing about the refusal.
func TestARefusedAutomaticStartTakesBackTheSavedRuntime(t *testing.T) {
	const state = "connectors.secureMcp.runtime.state"
	for name, failing := range map[string]string{"written": "", "a write that fails": "fail"} {
		w, first := newWorld(t, "stopped")
		if outcome := run(t, first, StartCommand{}); outcome.Status != Done || w.document.Text(state) != "ready" {
			t.Fatal(name, "nothing was saved as running:", outcome.Status, outcome.Code)
		}
		// The next lifetime: nothing runs, and a Stop of the last one is released.
		w.running, w.opened = false, nil
		w.answers["original-stop"], w.answers["stopped"] = "released", failing
		outcome := run(t, w.service(), StartCommand{Resume: true, Repair: true})
		want := ""
		if failing != "" {
			want = "ready"
		}
		if outcome.Status != Refused || outcome.Code != string(connector.RefusedStopUnconfirmed) ||
			len(w.opened) != 0 || w.document.Text(state) != want {
			t.Fatal(name, outcome.Status, outcome.Code, w.document.Text(state))
		}
	}
}

func TestASecondStartIsRefusedAtOnce(t *testing.T) {
	w, s := newWorld(t, "stopped")
	var second, held Outcome
	w.hooks["open"] = func() {
		second = run(t, s, StartCommand{})
		held = run(t, s, StartCommand{Held: true})
	}
	if first := run(t, s, StartCommand{}); first.Status != Done {
		t.Fatal(first.Code)
	}
	for _, outcome := range []Outcome{second, held} {
		if outcome.Status != Refused || outcome.Code != string(connector.RefusedRunning) {
			t.Fatal(outcome.Status, outcome.Code)
		}
	}
}

func TestAHeldStartRequiresWhatItsCallerHolds(t *testing.T) {
	for name, hold := range map[string]func(*world){
		"neither":          func(*world) {},
		"only the slot":    func(w *world) { w.claimed = true },
		"only reservation": func(w *world) { w.reserved = true },
		"a check's slot":   func(w *world) { w.reserved, w.shared = true, true },
	} {
		w, s := newWorld(t, "stopped")
		hold(w)
		outcome := run(t, s, StartCommand{Held: true})
		if outcome.Status != Refused || outcome.Code != string(connector.RefusedAuthority) || len(w.calls()) != 0 {
			t.Fatal(name, outcome.Status, outcome.Code, w.calls())
		}
	}
}

func TestAWithdrawnStartWaitsForWhatItSent(t *testing.T) {
	w, s := newWorld(t, "stopped")
	var settled <-chan struct{}
	w.hooks["start"] = func() {
		result, _ := s.Withdraw(context.Background(), WithdrawCommand{})
		settled = result.Settled
		select {
		case <-settled:
			t.Error("settled while the start is under way")
		default:
		}
	}
	outcome := run(t, s, StartCommand{})
	<-settled
	if outcome.Status != Unknown || outcome.Code != string(connector.RefusedUnknown) {
		t.Fatal(outcome.Status, outcome.Code)
	}
	// What was sent is recorded, and no challenge is published after it.
	if runtime := w.runtime(t); runtime == nil || runtime.State != connector.RuntimeReady || w.called("challenge") {
		t.Fatal(runtime, w.calls())
	}
}

// The read of what the client runs may take long: a withdrawal ends it.
func TestAWithdrawalEndsTheReadOfTheResources(t *testing.T) {
	w, s := newWorld(t, "stopped")
	w.hooks["resources"] = func() { withdraw(t, w, s) }
	outcome := run(t, s, StartCommand{})
	if !errors.Is(w.resourcesEnded, context.Canceled) || outcome.Status == Done || w.called("configure") {
		t.Fatal(w.resourcesEnded, outcome.Status, w.calls())
	}
}

// The reads of what the client runs and is, and its doctor, may take long: a
// withdrawal ends them. One that failed so found nothing wrong: the start answers
// as any withdrawn one does, never with the step's own refusal, and records
// nothing. Before the open nothing was written, so the answer is refused.
func TestAWithdrawnReadIsToldAsAWithdrawalAndRecordsNothing(t *testing.T) {
	for step, status := range map[string]Status{"probe": Refused, "resources": Unknown, "doctor": Unknown} {
		for _, by := range []string{"cancel", "quit"} {
			w, s := newWorld(t, "stopped")
			if step == "probe" {
				// A shipped client that is not the saved one is probed first.
				s.deps.Shipped = func() *client.TunnelExecutable {
					return &client.TunnelExecutable{Path: "/shipped", SHA256: build}
				}
			}
			w.hooks[step] = func() {
				// Quit closes the desktop's admission, then stops.
				if by == "quit" {
					w.mu.Lock()
					w.closed = true
					w.mu.Unlock()
				}
				withdraw(t, w, s)
			}
			outcome := run(t, s, StartCommand{})
			ended := map[string]error{"probe": w.probeEnded, "resources": w.resourcesEnded, "doctor": w.doctorEnded}[step]
			if !errors.Is(ended, context.Canceled) {
				t.Fatal(step, by, "was not ended", ended, w.calls())
			}
			if outcome.Status != status || outcome.Code != string(connector.RefusedStart) {
				t.Fatal(step, by, outcome.Status, outcome.Code, w.calls())
			}
			recorded := slices.ContainsFunc(w.calls(), func(event string) bool {
				return event == "client" || event == "challenge" || event == "start" || strings.HasPrefix(event, "runtime")
			})
			if recorded {
				t.Fatal(step, by, "recorded", w.calls())
			}
		}
	}
}

// A desktop that is gone admits nothing more: a start under way sends nothing
// further and waits for no client, and no later one begins an effect.
func TestAnAbandonedStartSendsNothingAndWaitsForNoClient(t *testing.T) {
	abandon := func(s *Service) {
		if _, err := s.Signal(context.Background(), SignalCommand{Signal: Abandoned}); err != nil {
			t.Fatal(err)
		}
	}
	w, s := newWorld(t, "stopped")
	w.hooks["doctor"] = func() { abandon(s) }
	if outcome := run(t, s, StartCommand{}); outcome.Status == Done || w.called("start") {
		t.Fatal(outcome.Status, w.calls())
	}

	w, s = newWorld(t, "stopped")
	w.hooks["start"] = func() { abandon(s) }
	outcome := run(t, s, StartCommand{})
	if outcome.Status != Unknown || outcome.Code != string(connector.RefusedUnknown) || w.called("challenge") {
		t.Fatal(outcome.Status, outcome.Code, w.calls())
	}
	if runtime := w.runtime(t); runtime != nil && runtime.State == connector.RuntimeReady {
		t.Fatal("recorded as ready", w.calls())
	}

	w, s = newWorld(t, "stopped")
	abandon(s)
	if outcome := run(t, s, StartCommand{}); outcome.Status == Done || w.called("open") || w.called("configure") {
		t.Fatal(outcome.Status, w.calls())
	}
}

// What the client runs from is read again after the tunnel's wait: where it
// cannot be confirmed, or is somewhere else, nothing is spawned.
func TestResourcesThatChangeWhileTheTunnelWaitsSpawnNothing(t *testing.T) {
	for name, change := range map[string]func(*world){
		"changed": func(w *world) { w.answers["resources"] = "fail" },
		"moved":   func(w *world) { w.entry = "/other" },
	} {
		w, s := newWorld(t, "stopped")
		w.hooks["preparing"] = func() { change(w) }
		outcome := run(t, s, StartCommand{})
		if outcome.Status == Done || outcome.Code != string(connector.RefusedUnreachable) || w.called("start") {
			t.Fatal(name, outcome.Status, outcome.Code, w.calls())
		}
	}
}

// Every question before an effect is asked: a withdrawal that arrives during one
// step sends nothing more.
func TestNothingIsSentAfterAWithdrawal(t *testing.T) {
	order := []string{"original-stop", "verify", "key", "receipt-clear", "open", "prepare", "resources", "configure",
		"profile-write", "doctor"}
	for i, step := range order {
		w, s := newWorld(t, "stopped")
		w.hooks[step] = func() {
			if _, err := s.Withdraw(context.Background(), WithdrawCommand{}); err != nil {
				t.Fatal(err)
			}
		}
		outcome := run(t, s, StartCommand{})
		if outcome.Status == Done || !slices.Equal(w.calls(), order[:i+1]) {
			t.Fatal(step, outcome.Code, w.calls())
		}
	}
}

// A step that a withdrawal refused did nothing: the start answers withdrawn and
// records nothing.
func TestAStepRefusedByAWithdrawalRecordsNothing(t *testing.T) {
	for step, never := range map[string]string{
		"resources": "configure", "writing": "profile-write", "diagnosing": "doctor",
	} {
		w, s := newWorld(t, "stopped")
		if step == "resources" {
			w.answers[step] = "fail"
		}
		w.hooks[step] = func() { withdraw(t, w, s) }
		outcome := run(t, s, StartCommand{})
		if outcome.Code != string(connector.RefusedStart) || w.runtime(t) != nil || w.called(never) {
			t.Fatal(step, outcome.Status, outcome.Code, w.calls())
		}
	}
}

// Each effect of a start with the call during which a withdrawal still holds it
// back. An effect of a run that has no line fails the test: a new one needs its
// question before it and its line here. The rest are reads, the steps of one
// Stop after it began and the records of how something sent ended.
func TestEveryEffectIsAskedAbout(t *testing.T) {
	unasked := []string{"original-stop", "probe", "verify", "key", "resources",
		"wait-stop", "tunnel-stop", "close-session", "confirm-stop", "runtime:ready"}
	// The announcement of a Stop changes nothing.
	unasked = append(unasked, "closing")
	launch := [][2]string{
		{"receipt-clear", "key"}, {"open", "receipt-clear"}, {"prepare", "open"}, {"configure", "resources"},
		{"profile-write", "writing"}, {"doctor", "diagnosing"}, {"start", "preparing"}, {"challenge", "runtime:ready"},
	}
	for name, c := range map[string]struct {
		document string
		command  StartCommand
		answers  map[string]string
		effects  [][2]string
	}{
		"a start":  {"stopped", StartCommand{}, nil, append([][2]string{{"client", "probe"}}, launch...)},
		"a repair": {"ready", StartCommand{Repair: true}, nil, append([][2]string{{"begin-stop", "revision"}, {"stopped", "confirm-stop"}, {"client", "probe"}, {"app", "challenge"}}, launch...)},
		"a resume of an unfit client": {"stopped", StartCommand{Resume: true}, map[string]string{"verify": "fail"},
			[][2]string{{"stopped", "revision"}, {"client", "probe"}, {"stopped", "verify"}}},
		"a start without its key": {"stopped", StartCommand{}, map[string]string{"key": "missing"},
			[][2]string{{"client", "probe"}, {"credential", "key"}}},
	} {
		t.Run(name, func(t *testing.T) {
			world := func() (*world, *Service) {
				w, s := newWorld(t, c.document)
				w.running = c.command.Repair
				maps.Copy(w.answers, c.answers)
				s.deps.Shipped = func() *client.TunnelExecutable {
					return &client.TunnelExecutable{Path: "/shipped", SHA256: build}
				}
				return w, s
			}
			w, s := world()
			run(t, s, c.command)
			made := map[string]int{}
			for _, event := range w.calls() {
				if !slices.Contains(unasked, event) {
					made[event]++
				}
			}
			listed := map[string]int{}
			for _, line := range c.effects {
				listed[line[0]]++
			}
			if !maps.Equal(made, listed) {
				t.Fatal("effects without a line, or lines without an effect", made, listed, w.calls())
			}
			for _, line := range c.effects {
				effect, during := line[0], line[1]
				w, s := world()
				at := -1
				w.hooks[during] = func() {
					if at < 0 {
						at = len(w.calls())
						withdraw(t, w, s)
					}
				}
				run(t, s, c.command)
				if at < 0 || slices.Contains(w.calls()[at:], effect) {
					t.Error(effect, "after a withdrawal during", during, w.calls())
				}
			}
		})
	}
}

func TestQuitAfterTheLastStepSendsNoStart(t *testing.T) {
	w, s := newWorld(t, "stopped")
	w.hooks["doctor"] = func() { w.closed = true }
	outcome := run(t, s, StartCommand{})
	if outcome.Status != Unknown || outcome.Code != string(connector.RefusedStart) || w.called("start") {
		t.Fatal(outcome.Status, outcome.Code, w.calls())
	}
}

func TestAWithdrawalWhileTheTunnelPreparesSpawnsNothing(t *testing.T) {
	w, s := newWorld(t, "stopped")
	w.hooks["preparing"] = func() {
		if _, err := s.Withdraw(context.Background(), WithdrawCommand{}); err != nil {
			t.Fatal(err)
		}
	}
	outcome := run(t, s, StartCommand{})
	if outcome.Code != string(connector.RefusedStart) || w.called("start") || w.runtime(t) != nil {
		t.Fatal(outcome.Status, outcome.Code, w.calls())
	}
}

func TestAStartOfUnknownFateIsRecordedAsUnknown(t *testing.T) {
	w, s := newWorld(t, "stopped")
	w.answers["start"] = "lost"
	outcome := run(t, s, StartCommand{})
	if outcome.Status != Unknown || outcome.Code != string(connector.RefusedUnknown) || !w.called("runtime:outcome_unknown") {
		t.Fatal(outcome.Status, outcome.Code, w.calls())
	}
}

func withdraw(t *testing.T, _ *world, s *Service) {
	t.Helper()
	if _, err := s.Withdraw(context.Background(), WithdrawCommand{}); err != nil {
		t.Fatal(err)
	}
}

// A withdrawn start without a known end records nothing, which nothing could
// clear: the Stop decides closure. Until it is confirmed the process refuses.
func TestAWithdrawnStartOfUnknownEndIsSettledByTheStop(t *testing.T) {
	quit := func(_ *testing.T, w *world, _ *Service) { w.closed = true }
	for name, c := range map[string]struct {
		answer string
		during func(*testing.T, *world, *Service)
	}{
		"withdrawn":                  {"lost", withdraw},
		"a Quit no longer waits on":  {"", quit},
		"withdrawn, told as a value": {"unknown", withdraw},
	} {
		t.Run(name, func(t *testing.T) {
			w, s := newWorld(t, "stopped")
			w.answers["start"] = c.answer
			w.hooks["start"] = func() { c.during(t, w, s) }
			outcome := run(t, s, StartCommand{})
			if outcome.Status != Unknown || outcome.Code != string(connector.RefusedUnknown) || w.runtime(t) != nil {
				t.Fatal(outcome.Status, outcome.Code, w.calls())
			}
			w.closed = false
			clear(w.answers)
			clear(w.hooks)
			if again := run(t, s, StartCommand{}); again.Code != string(connector.RefusedRunning) {
				t.Fatal(again.Status, again.Code)
			}
			w.answers["wait-stop"] = "fail"
			if repair := run(t, s, StartCommand{Repair: true}); repair.Code != string(connector.RefusedStopUnconfirmed) {
				t.Fatal(repair.Status, repair.Code)
			}
			clear(w.answers)
			if _, end := s.halt(context.Background(), connector.EndedByLoss, new(capability.StartRevision)); end != haltConfirmed {
				t.Fatal("the stop was not confirmed", w.calls())
			}
			if next := run(t, w.service(), StartCommand{}); next.Status != Done {
				t.Fatal(next.Status, next.Code)
			}
		})
	}
}

// An unknown open or configuration is recorded whether or not it was withdrawn,
// as the desktop records it.
func TestAWithdrawnOpenOrConfigurationOfUnknownEndIsRecorded(t *testing.T) {
	for _, step := range []string{"open", "configure"} {
		t.Run(step, func(t *testing.T) {
			w, s := newWorld(t, "stopped")
			w.answers[step] = "lost"
			w.hooks[step] = func() { withdraw(t, w, s) }
			outcome := run(t, s, StartCommand{})
			if outcome.Status != Unknown || outcome.Code != string(connector.RefusedUnknown) {
				t.Fatal(outcome.Status, outcome.Code)
			}
			w.events = nil
			clear(w.answers)
			clear(w.hooks)
			next := run(t, w.service(), StartCommand{})
			if next.Status != Refused || next.Code != string(connector.RefusedUnknown) || w.called("open") {
				t.Fatal(next.Status, next.Code, w.calls())
			}
		})
	}
}

// The doctor only reads, so even a lost answer of it records an unreachable
// runtime, which a later start clears.
func TestALostDoctorAnswerIsNotAnUnknownRuntime(t *testing.T) {
	w, s := newWorld(t, "stopped")
	w.answers["doctor"] = "lost"
	outcome := run(t, s, StartCommand{})
	if runtime := w.runtime(t); outcome.Code != string(connector.RefusedDoctor) || runtime == nil ||
		runtime.State != connector.RuntimeUnreachable {
		t.Fatal(outcome.Status, outcome.Code, w.calls())
	}
}

// A step that failed before the client was started leaves no client: the start
// says so beside its answer, which is unknown after the open.
func TestAFailedStepBeforeTheClientSaysItIsGone(t *testing.T) {
	for step, code := range map[string]connector.Refusal{"configure": connector.RefusedConfigure, "doctor": connector.RefusedDoctor} {
		w, s := newWorld(t, "stopped")
		w.answers[step] = "refused"
		if outcome := run(t, s, StartCommand{}); outcome.Status != Unknown || outcome.Code != string(code) || !outcome.Gone {
			t.Fatal(step, outcome.Status, outcome.Code, outcome.Gone, w.calls())
		}
	}
}

func TestAnOpenNobodyClassifiedIsUnknown(t *testing.T) {
	for _, answer := range []string{"bare", "crossed"} {
		w, s := newWorld(t, "stopped")
		w.answers["open"] = answer
		outcome := run(t, s, StartCommand{})
		request := w.opened[0]
		// The attempt keeps its identities; it is never permission to open again.
		want := Attempt{RequestID: request.RequestID, OperationID: request.OperationID, Unknown: true}
		if outcome.Status != Unknown || outcome.Code != string(connector.RefusedUnknown) ||
			outcome.Attempt == nil || *outcome.Attempt != want || len(w.opened) != 1 {
			t.Fatal(answer, outcome.Status, outcome.Code, outcome.Attempt)
		}
		runtime := w.runtime(t)
		if runtime == nil || runtime.State != connector.RuntimeUnknown ||
			runtime.RuntimeGeneration != connector.LostOpenGeneration(request.RequestID, request.OperationID) {
			t.Fatal(answer, runtime)
		}
	}
}

// An unknown runtime that could not be saved still restricts this process.
func TestALostUnknownRecordRestrictsLaterStarts(t *testing.T) {
	w, s := newWorld(t, "stopped")
	w.answers["open"], w.answers["runtime:outcome_unknown"] = "bare", "fail"
	if first := run(t, s, StartCommand{}); first.Status != Unknown {
		t.Fatal(first.Code)
	}
	w.events = nil
	again := run(t, s, StartCommand{Repair: true})
	if again.Status != Refused || again.Code != string(connector.RefusedUnknown) || w.called("open") {
		t.Fatal(again.Status, again.Code, w.calls())
	}
}

// The order against Stops is taken at admission, before the first effect: a Stop
// somebody else asks at any later moment refuses the preparation.
func TestANewerStopOutranksThePreparation(t *testing.T) {
	w, s := newWorld(t, "ready")
	w.running, w.stops = true, 4
	outcome := run(t, s, StartCommand{Repair: true})
	// The repair's own Stop is counted.
	if outcome.Status != Done || w.prepared != (capability.StartRevision{Lifetime: "host", Stop: 5}) {
		t.Fatal(outcome.Code, w.prepared)
	}
	for _, c := range []struct {
		document string
		command  StartCommand
		steps    []string
	}{
		{"stopped", StartCommand{}, []string{"unconfirmed", "probe", "verify", "key", "receipt-clear", "open", "prepare"}},
		{"ready", StartCommand{Repair: true}, []string{"wait-stop", "close-session", "confirm-stop", "stopped", "probe", "open"}},
	} {
		for _, step := range c.steps {
			w, s := newWorld(t, c.document)
			w.running = c.command.Repair
			s.deps.Shipped = func() *client.TunnelExecutable {
				return &client.TunnelExecutable{Path: "/shipped", SHA256: build}
			}
			asked := false
			w.hooks[step] = func() { asked = true; w.foreign() }
			outcome := run(t, s, c.command)
			if !asked || outcome.Code != string(connector.RefusedStopUnconfirmed) || w.called("configure") {
				t.Fatal(c.command, step, asked, outcome.Status, outcome.Code, w.calls())
			}
		}
	}
}

func TestAStartAndARepairHaveARowOfTheirOwn(t *testing.T) {
	const done, repaired = `connection.start "" false`, `connection.repair "" false`
	for name, one := range map[string]struct {
		document string
		command  StartCommand
		given    func(*world)
		rows     []string
	}{
		"the owner's": {"stopped", StartCommand{}, nil, []string{"You connection.start pending", done}},
		"of a launch": {"stopped", StartCommand{Resume: true}, nil, []string{"Setup connection.start pending", done}},
		// The repair's own halt is part of it.
		"a repair": {"ready", StartCommand{Repair: true}, func(w *world) { w.running = true },
			[]string{"You connection.repair pending", repaired}},
		// A start of a change that holds already is that change's.
		"held": {"stopped", StartCommand{Held: true}, func(w *world) { w.reserved, w.claimed = true, true }, nil},
		"a taken slot": {"stopped", StartCommand{}, func(w *world) { w.claimed = true },
			[]string{"You connection.start pending", `connection.start "CONNECTOR_ALREADY_RUNNING" false`}},
		"a lost open": {"stopped", StartCommand{}, func(w *world) { w.answers["open"] = "bare" },
			[]string{"You connection.start pending", `connection.start "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN" true`}},
		"a failed doctor": {"stopped", StartCommand{}, func(w *world) { w.answers["doctor"] = "lost" },
			[]string{"You connection.start pending", `connection.start "CONNECTOR_DOCTOR_FAILED" false`}},
	} {
		w, s := newWorld(t, one.document)
		if one.given != nil {
			one.given(w)
		}
		run(t, s, one.command)
		t.Log(name)
		w.wrote(t, one.rows...)
	}
}

// The log reads an end without a code as done.
func TestWhatWasNotDoneIsNeverToldAsDone(t *testing.T) {
	for _, status := range []Status{Refused, Unknown} {
		if end := startEnd(Outcome{Status: status}); end.Code != string(connector.RefusedStart) {
			t.Fatal(status, end)
		}
	}
}

// held takes a hold of the resume and answers its release.
func hold(t *testing.T, s *Service) func(context.Context) {
	t.Helper()
	got, err := s.HoldResume(context.Background(), HoldResumeCommand{})
	if err != nil {
		t.Fatal(err)
	}
	return got.Release
}

// What the owner took back and the settings do not say keeps every start but his
// own off, in this process and the next, until a start of his is done.
func TestOnlyTheOwnersStartConnectsOverAHeldResume(t *testing.T) {
	const state = "connectors.secureMcp.runtime.state"
	for name, row := range map[string]struct {
		given     func(*world)
		restarted bool
	}{
		"in this process":     {func(*world) {}, false},
		"after a restart":     {func(*world) {}, true},
		"without a mark":      {func(w *world) { w.answers["mark"] = "lost" }, false},
		"a mark that is lost": {func(w *world) { w.answers["read-mark"] = "lost" }, true},
	} {
		w, s := newWorld(t, "stopped")
		if outcome := run(t, s, StartCommand{}); outcome.Status != Done {
			t.Fatal(name, "nothing was connected:", outcome.Status, outcome.Code)
		}
		w.running, w.opened = false, nil
		row.given(w)
		hold(t, s)
		if row.restarted {
			s = w.service()
		}
		outcome := run(t, s, StartCommand{Resume: true, Repair: true})
		if outcome.Status != Refused || outcome.Code != string(connector.RefusedStopUnconfirmed) ||
			len(w.opened) != 0 || w.document.Text(state) != "" {
			t.Fatal(name, outcome.Status, outcome.Code, w.document.Text(state))
		}
		if outcome = run(t, s, StartCommand{}); outcome.Status != Done || s.resumeHeld() || w.mark {
			t.Fatal(name, "the owner's own start:", outcome.Status, outcome.Code, s.resumeHeld(), w.mark)
		}
	}
	w, s, original := lost(t)
	hold(t, s)
	recovered := recovery(t, s, RecoverCommand{Original: original})
	if recovered.Status == Done || recovered.Code != string(connector.RefusedStopUnconfirmed) || len(w.opened) != 0 {
		t.Fatal(recovered.Status, recovered.Code, w.calls())
	}
}

// A release removes what its own hold alone put there.
func TestAHoldIsTakenBackOnlyWhereItStandsAlone(t *testing.T) {
	ctx := context.Background()
	w, s := newWorld(t, "stopped")
	check := func(when string, held, mark bool) {
		t.Helper()
		if s.resumeHeld() != held || w.mark != mark {
			t.Fatal(when, s.resumeHeld(), w.mark)
		}
	}
	hold(t, s)(ctx)
	check("alone", false, false)
	first, second := hold(t, s), hold(t, s)
	first(ctx)
	check("an earlier one", true, true)
	second(ctx)
	check("one that did not make the mark", true, true)
	s = w.service()
	hold(t, s)(ctx)
	check("over a mark from before this process", false, true)
	w.mark, w.answers["mark"] = false, "lost"
	release := hold(t, s)
	check("without a mark", true, false)
	release(ctx)
	check("without a mark, taken back", false, false)
}

// The owner's start ends the holds taken before it, never one taken while it
// ran.
func TestAHoldTakenWhileTheOwnersStartRunsStays(t *testing.T) {
	w, s := newWorld(t, "stopped")
	w.hooks["start"] = func() { hold(t, s) }
	if outcome := run(t, s, StartCommand{}); outcome.Status != Done {
		t.Fatal(outcome.Status, outcome.Code)
	}
	if !s.resumeHeld() || !w.mark {
		t.Fatal("the later hold was lost:", s.resumeHeld(), w.mark)
	}
}

// Over a pending original stop the owner is told what ends it; a start of
// Farol's own is told that a change holds.
func TestAPendingOriginalStopRefusesEveryStart(t *testing.T) {
	for name, row := range map[string]struct {
		command StartCommand
		code    string
	}{
		"the owner's": {StartCommand{}, codeStopUnfinished},
		"a repair":    {StartCommand{Repair: true}, codeStopUnfinished},
		"of a launch": {StartCommand{Resume: true}, string(connector.RefusedAuthority)},
	} {
		w, s := newWorld(t, "stopped")
		w.foreign()
		outcome := run(t, s, row.command)
		if outcome.Status != Refused || outcome.Code != row.code || len(w.opened) != 0 {
			t.Error(name, outcome.Status, outcome.Code, w.calls())
		}
	}
}
