package start

import (
	"context"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func drained(t *testing.T, s *Capability, ctx context.Context) capabilityport.ConnectionAnswer {
	t.Helper()
	return s.Drain(ctx)
}

// heeding is a lifecycle which a cancelled caller does not reach.
type heeding struct {
	*world
}

func (h heeding) BeginStop(ctx context.Context) (connector.StartRevision, error) {
	if err := ctx.Err(); err != nil {
		return connector.StartRevision{}, err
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
	if outcome.Status != connector.RecordDone || outcome.Code != "" || w.running || !w.called("confirm-stop") {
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
	var outcome capabilityport.ConnectionAnswer
	w.hooks["hold"] = func() {
		w.claimed = true
		outcome = drained(t, s, context.Background())
	}
	if other := run(t, s, connector.StartByOwner); other.Status != connector.RecordRefused {
		t.Fatal(other.Status, other.Code)
	}
	if outcome.Status != connector.RecordDone || w.running {
		t.Fatal(outcome.Status, outcome.Code, w.calls())
	}
}

func TestADrainThatIsNotConfirmedIsUnknown(t *testing.T) {
	for _, fails := range []string{"begin-stop", "wait-stop", "tunnel-stop", "close-session", "confirm-stop"} {
		w, s := newWorld(t, "ready")
		w.running, w.reserved, w.claimed = true, true, true
		w.answers[fails] = "fail"
		outcome := drained(t, s, context.Background())
		if outcome.Status != connector.RecordUnknown || outcome.Code != string(domain.ErrConnectorStopUnconfirmed) {
			t.Fatal(fails, outcome.Status, outcome.Code)
		}
	}
}

// The short way of a fresh session asked the session: that is not untouched.
func TestAFreshSessionThatDoesNotCloseIsUnknown(t *testing.T) {
	w, s := newWorld(t, "ready")
	w.fresh, w.reserved, w.claimed = true, true, true
	w.answers["close-session"] = "fail"
	if outcome := drained(t, s, context.Background()); outcome.Status != connector.RecordUnknown || !w.called("close-session") {
		t.Fatal(outcome.Status, outcome.Code, w.calls())
	}
}

// An original stop may show only at the look the stop itself takes. Nothing was
// asked then, so the drain is refused and not unconfirmed.
func TestADrainThatBeganNothingIsRefused(t *testing.T) {
	for _, second := range []string{"restricted", "fail"} {
		w, s := newWorld(t, "ready")
		w.running, w.reserved, w.claimed = true, true, true
		w.hooks["original-stop"] = func() { w.answers["original-stop"] = second }
		outcome := drained(t, s, context.Background())
		if outcome.Status != connector.RecordRefused || outcome.Code != string(domain.ErrConnectorAuthority) || !w.running ||
			!slices.Equal(w.calls(), []string{"original-stop", "original-stop"}) {
			t.Fatal(second, outcome.Status, outcome.Code, w.calls())
		}
	}
}

func TestADrainWithoutItsHoldsStopsNothing(t *testing.T) {
	for name, given := range map[string]func(*world){
		"no holds":          func(*world) {},
		"only the slot":     func(w *world) { w.claimed = true },
		"only reservation":  func(w *world) { w.reserved = true },
		"a check's slot":    func(w *world) { w.reserved, w.shared = true, true },
		"no owner":          func(w *world) { w.ownerless, w.claimed = true, true },
		"an original stop":  func(w *world) { w.reserved, w.claimed, w.answers["original-stop"] = true, true, "restricted" },
		"an unreadable one": func(w *world) { w.reserved, w.claimed, w.answers["original-stop"] = true, true, "fail" },
	} {
		w, s := newWorld(t, "ready")
		w.running = true
		given(w)
		outcome := drained(t, s, context.Background())
		if outcome.Status != connector.RecordRefused || outcome.Code != string(domain.ErrConnectorAuthority) || !w.running ||
			w.called("begin-stop") || w.called("close-session") {
			t.Fatal(name, outcome.Status, outcome.Code, w.calls())
		}
	}
}

func TestTheResumeIsAnsweredByTheStartOwner(t *testing.T) {
	ctx := context.Background()
	w, s := newWorld(t, "stopped")
	if state := s.State(); state.Running || state.Unresolved || state.Starting {
		t.Fatalf("%+v", state)
	}
	w.claimed = true
	if answer := s.Start(ctx, capabilityport.ConnectionStart{}); answer.Status != connector.RecordRefused || answer.Code != "CONNECTOR_ALREADY_RUNNING" {
		t.Fatal(answer)
	}
	w.claimed = false
	// Without the holds of the resume nothing is stopped.
	if answer := s.Drain(ctx); answer.Status != connector.RecordRefused || answer.Code != "AUTHORITY_CHANGE_IN_PROGRESS" {
		t.Fatal(answer)
	}
}
