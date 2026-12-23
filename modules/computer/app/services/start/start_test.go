package start

import (
	"context"
	"slices"
	"testing"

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
		"configure", "doctor", "start", "runtime:ready", "challenge"}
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
	order := []string{"original-stop", "verify", "key", "receipt-clear", "open", "prepare", "resources", "configure", "doctor"}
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

// What was sent and has no known end is recorded although the start was
// withdrawn: a process that dies before a confirmed stop reads no clean
// settings.
func TestAWithdrawnEffectOfUnknownEndRestrictsTheNextProcess(t *testing.T) {
	withdraw := func(t *testing.T, w *world, s *Service) {
		if _, err := s.Withdraw(context.Background(), WithdrawCommand{}); err != nil {
			t.Fatal(err)
		}
	}
	quit := func(_ *testing.T, w *world, _ *Service) { w.closed = true }
	for name, c := range map[string]struct {
		step, answer string
		during       func(*testing.T, *world, *Service)
	}{
		"an open":                           {"open", "lost", withdraw},
		"a configuration":                   {"configure", "lost", withdraw},
		"a start":                           {"start", "lost", withdraw},
		"a start a Quit no longer waits on": {"start", "", quit},
	} {
		t.Run(name, func(t *testing.T) {
			w, s := newWorld(t, "stopped")
			w.answers[c.step] = c.answer
			w.hooks[c.step] = func() { c.during(t, w, s) }
			outcome := run(t, s, StartCommand{})
			if outcome.Status != Unknown || outcome.Code != string(connector.RefusedUnknown) {
				t.Fatal(outcome.Status, outcome.Code)
			}
			w.closed, w.running, w.events = false, false, nil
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

func TestANewerStopOutranksThePreparation(t *testing.T) {
	w, s := newWorld(t, "ready")
	w.running = true
	w.stops = 4
	outcome := run(t, s, StartCommand{Repair: true})
	// The repair's own stop is counted; a later one is not.
	if outcome.Status != Done || w.prepared != 5 {
		t.Fatal(outcome.Code, w.prepared)
	}
}
