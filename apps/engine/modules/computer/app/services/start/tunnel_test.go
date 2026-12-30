package start

import (
	"context"
	"testing"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Resources that are not confirmed refuse the start before anything is written
// or spawned, although the program the client runs does not come from them.
func TestAStartWithoutItsResourcesSpawnsNothing(t *testing.T) {
	w, s := newWorld(t, "stopped")
	w.answers["resources"] = "fail"
	outcome := run(t, s, StartCommand{})
	if outcome.Status == connector.RecordDone || outcome.Code != string(connector.RefusedConfigure) || w.called("configure") || w.called("start") {
		t.Fatal(outcome.Status, outcome.Code, w.calls())
	}
}

// What the client runs from is read again after the tunnel's wait: where it
// cannot be confirmed, or is somewhere else, nothing is spawned.
func TestResourcesThatChangeWhileTheTunnelWaitsSpawnNothing(t *testing.T) {
	for name, change := range map[string]func(*world){
		"changed": func(w *world) { w.answers["resources"] = "fail" },
		"moved":   func(w *world) { w.directory = "/other" },
	} {
		w, s := newWorld(t, "stopped")
		w.hooks["preparing"] = func() { change(w) }
		outcome := run(t, s, StartCommand{})
		if outcome.Status == connector.RecordDone || outcome.Code != string(connector.RefusedUnreachable) || w.called("start") {
			t.Fatal(name, outcome.Status, outcome.Code, w.calls())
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
