package start

import (
	"context"
	"slices"
	"testing"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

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

func withdraw(t *testing.T, _ *world, s *Service) {
	t.Helper()
	if _, err := s.Withdraw(context.Background(), WithdrawCommand{}); err != nil {
		t.Fatal(err)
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
	again := run(t, s, StartCommand{Intent: connector.RepairByOwner})
	if again.Status != Refused || again.Code != string(connector.RefusedUnknown) || w.called("open") {
		t.Fatal(again.Status, again.Code, w.calls())
	}
}
