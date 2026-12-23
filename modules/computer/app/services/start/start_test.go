package start

import (
	"context"
	"slices"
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
		"configure", "profile-write", "doctor", "start", "runtime:ready", "challenge"}
	if outcome.Status != Done || outcome.Evidence == nil || !slices.Equal(w.calls(), want) {
		t.Fatal(outcome.Status, outcome.Code, w.calls())
	}
	if w.reserved || w.claimed {
		t.Fatal("the start kept its reservation or slot")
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
			if _, stopped := s.halt(context.Background(), new(capability.StartRevision)); !stopped {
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
			s.deps.Shipped = &client.TunnelExecutable{Path: "/shipped", SHA256: build}
			asked := false
			w.hooks[step] = func() { asked = true; w.foreign() }
			outcome := run(t, s, c.command)
			if !asked || outcome.Code != string(connector.RefusedStopUnconfirmed) || w.called("configure") {
				t.Fatal(c.command, step, asked, outcome.Status, outcome.Code, w.calls())
			}
		}
	}
}
