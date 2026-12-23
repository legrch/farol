package start

import (
	"context"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/modules/computer/domain/connector"
)

func drained(t *testing.T, s *Service, ctx context.Context) Outcome {
	t.Helper()
	result, err := s.Drain(ctx, DrainCommand{})
	if err != nil {
		t.Fatal(err)
	}
	return result.Outcome
}

// heeding is a lifecycle which a cancelled caller does not reach.
type heeding struct{ *world }

func (h heeding) BeginStop(ctx context.Context) (capability.StartRevision, error) {
	if err := ctx.Err(); err != nil {
		return capability.StartRevision{}, err
	}
	return h.world.BeginStop(ctx)
}

func TestADrainIsTheConfirmedStopUnderTheCallersHolds(t *testing.T) {
	w, s := newWorld(t, "ready")
	w.running, w.reserved, w.claimed = true, true, true
	// The caller's cancellation does not interrupt a stop.
	s.deps.Lifecycle = heeding{w}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	outcome := drained(t, s, ctx)
	if outcome.Status != Done || outcome.Code != "" || w.running || !w.called("confirm-stop") {
		t.Fatal(outcome.Status, outcome.Code, w.calls())
	}
	// Nothing of the runtime is recorded: that is the caller's to do.
	if w.called("stopped") {
		t.Fatal(w.calls())
	}
}

// A start which has not been refused at the holds yet does not refuse the drain.
func TestAnAttemptOnItsWayToRefusalDoesNotRefuseTheDrain(t *testing.T) {
	w, s := newWorld(t, "ready")
	w.running, w.reserved = true, true
	var outcome Outcome
	w.hooks["hold"] = func() {
		w.claimed = true
		outcome = drained(t, s, context.Background())
	}
	if other := run(t, s, StartCommand{}); other.Status != Refused {
		t.Fatal(other.Status, other.Code)
	}
	if outcome.Status != Done || w.running {
		t.Fatal(outcome.Status, outcome.Code, w.calls())
	}
}

func TestADrainThatIsNotConfirmedIsUnknown(t *testing.T) {
	for _, fails := range []string{"begin-stop", "wait-stop", "tunnel-stop", "close-session", "confirm-stop"} {
		w, s := newWorld(t, "ready")
		w.running, w.reserved, w.claimed = true, true, true
		w.answers[fails] = "fail"
		outcome := drained(t, s, context.Background())
		if outcome.Status != Unknown || outcome.Code != string(connector.RefusedStopUnconfirmed) {
			t.Fatal(fails, outcome.Status, outcome.Code)
		}
	}
}

func TestADrainWithoutItsHoldsStopsNothing(t *testing.T) {
	for name, given := range map[string]func(*world){
		"no holds":          func(*world) {},
		"only the slot":     func(w *world) { w.claimed = true },
		"only reservation":  func(w *world) { w.reserved = true },
		"an original stop":  func(w *world) { w.reserved, w.claimed, w.answers["original-stop"] = true, true, "restricted" },
		"an unreadable one": func(w *world) { w.reserved, w.claimed, w.answers["original-stop"] = true, true, "fail" },
	} {
		w, s := newWorld(t, "ready")
		w.running = true
		given(w)
		outcome := drained(t, s, context.Background())
		if outcome.Status != Refused || outcome.Code != string(connector.RefusedAuthority) || !w.running ||
			w.called("begin-stop") || w.called("close-session") {
			t.Fatal(name, outcome.Status, outcome.Code, w.calls())
		}
	}
}
