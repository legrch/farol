package start

import (
	"context"
	"strings"
	"testing"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// lost is a world whose saved runtime the open session and the tunnel serve.
func lost(t *testing.T) (*world, *Service, Transport) {
	t.Helper()
	w, s := newWorld(t, "ready")
	w.running = true
	held, err := settings.Held(w.document)
	if err != nil {
		t.Fatal(err)
	}
	return w, s, Transport{Binding: *w.binding, Revision: held.Revision, ComputerGeneration: held.Computer.Generation,
		ConnectorGeneration: held.Connector.Generation, RuntimeGeneration: held.Connector.Runtime.RuntimeGeneration}
}

func recovery(t *testing.T, s *Service, command RecoverCommand) *RecoverResult {
	t.Helper()
	return recoverOnce(t, ForRecovery(s, nil, nil), command)
}

func recoverOnce(t *testing.T, attempt recovering, command RecoverCommand) *RecoverResult {
	t.Helper()
	result, err := attempt.Recover(context.Background(), command)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

// Only an exact, settled closure is followed by a new open.
func TestRecoveryRequiresAnExactSettledClosure(t *testing.T) {
	for closure, code := range map[string]string{
		"nothing":           string(connector.RefusedStopUnconfirmed),
		"crossed":           string(connector.RefusedStopUnconfirmed),
		"fail":              string(connector.RefusedStopUnconfirmed),
		"pending_operation": "CONNECTOR_RECOVERY_PENDING_OPERATION",
		"operation_unknown": "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
		"authority_unknown": "CONNECTOR_RECOVERY_AUTHORITY_UNAVAILABLE",
		"unheard of":        "CONNECTOR_RECOVERY_UNAVAILABLE",
	} {
		w, s, original := lost(t)
		w.answers["close-session"] = closure
		result := recovery(t, s, RecoverCommand{Original: original})
		if result.Status != Unknown || result.Code != code || w.called("open") {
			t.Fatal(closure, result.Status, result.Code, w.calls())
		}
	}
}

func TestARecoveryOpensFromTheOldBinding(t *testing.T) {
	w, s, original := lost(t)
	// The window says that Farol is connecting again from this.
	var during StateResult
	w.hooks["open"] = func() { during = state(t, s) }
	result := recovery(t, s, RecoverCommand{Original: original})
	if !during.Recovering || !during.Starting || state(t, s).Recovering {
		t.Fatalf("%+v %+v", during, state(t, s))
	}
	if result.Status != connector.RecordDone || result.Disposition != "settled" {
		t.Fatal(result.Status, result.Code)
	}
	if from := w.opened[0].RecoveryFrom; from == nil || *from != original.Binding {
		t.Fatal(from)
	}
}

func TestARecoveryOfSomethingElseTouchesNothing(t *testing.T) {
	for name, change := range map[string]func(*world, *Transport, *recovering){
		"another revision": func(_ *world, o *Transport, _ *recovering) { o.Revision++ },
		"another binding":  func(_ *world, o *Transport, _ *recovering) { o.Binding.RuntimeID = "other" },
		"another runtime": func(_ *world, o *Transport, _ *recovering) {
			o.RuntimeGeneration = strings.Repeat("0", 64)
		},
		"an expired observation": func(_ *world, _ *Transport, c *recovering) {
			c.observed = func() bool { return false }
		},
		"a held slot":        func(w *world, _ *Transport, _ *recovering) { w.claimed = true },
		"a held reservation": func(w *world, _ *Transport, _ *recovering) { w.reserved = true },
		"a Quit":             func(w *world, _ *Transport, _ *recovering) { w.closed = true },
		"a configuration":    func(w *world, _ *Transport, _ *recovering) { w.configuring = true },
	} {
		w, s, original := lost(t)
		attempt := ForRecovery(s, nil, nil)
		change(w, &original, &attempt)
		result := recoverOnce(t, attempt, RecoverCommand{Original: original})
		if result.Status != connector.RecordRefused || result.Code != string(connector.RefusedAuthority) || len(w.calls()) != 0 {
			t.Fatal(name, result.Status, result.Code, w.calls())
		}
	}
}

// Sleep pauses a recovery only between the recorded stop and the new open.
func TestSleepPausesBetweenTheRecordedStopAndTheOpen(t *testing.T) {
	for resumes, want := range map[bool]Status{true: connector.RecordDone, false: Unknown} {
		w, s, original := lost(t)
		awake := true
		w.hooks["close-session"] = func() { awake = false }
		paused := false
		result := recoverOnce(t, ForRecovery(s, func() bool { return awake }, func(context.Context) func() bool {
			paused = w.called("stopped") && !w.called("open")
			if !resumes {
				return nil
			}
			return func() bool { return true }
		}), RecoverCommand{Original: original})
		if result.Status != want || !paused || w.called("open") != resumes {
			t.Fatal(resumes, result.Status, result.Code, w.calls())
		}
	}
}

// The observation of a recovery decides up to the launch. Once the client is
// started the start goes to its recorded end, whatever expires meanwhile.
func TestAnObservationThatExpiresAfterTheLaunchKeepsTheSuccessor(t *testing.T) {
	for _, event := range []Signal{suspended, invalidated, suppressed} {
		w, s, _ := lost(t)
		w.verdicts = repeated(connector.TransportExited, 1)
		w.hooks["start"] = func() { signal(t, s, event) }
		result := observe(t, s)
		if len(result.Reports) != 1 || result.Reports[0].Code != codeRecovered {
			t.Fatal(event, result.Reports, w.calls())
		}
		if runtime := w.runtime(t); runtime == nil || runtime.State != connector.RuntimeReady {
			t.Fatal(event, runtime, w.calls())
		}
		// Nobody has to stop it: it is supervised like any other.
		delete(w.hooks, "start")
		signal(t, s, resumed)
		w.verdicts = repeated(connector.TransportHealthy, 1)
		observe(t, s)
		if samples(w) != 2 {
			t.Fatal(event, w.calls())
		}
	}
}

func TestAnObservationThatExpiresBeforeTheLaunchStartsNothing(t *testing.T) {
	for _, event := range []Signal{suspended, invalidated, suppressed} {
		w, s, _ := lost(t)
		w.verdicts = repeated(connector.TransportExited, 1)
		w.hooks["preparing"] = func() { signal(t, s, event) }
		result := observe(t, s)
		if len(result.Reports) != 1 || result.Reports[0].Code != string(connector.RefusedAuthority) ||
			w.called("start") || w.runtime(t) != nil {
			t.Fatal(event, result.Reports, w.calls())
		}
	}
}

func TestANewerStopOutranksARecovery(t *testing.T) {
	for _, step := range []string{"close-session", "stopped", "open"} {
		w, s, original := lost(t)
		w.hooks[step] = w.foreign
		result := recovery(t, s, RecoverCommand{Original: original})
		if result.Code != string(connector.RefusedStopUnconfirmed) || w.called("configure") {
			t.Fatal(step, result.Status, result.Code, w.calls())
		}
	}
}
