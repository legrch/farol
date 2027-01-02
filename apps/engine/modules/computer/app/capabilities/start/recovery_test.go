package start

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// lost is a world whose saved runtime the open session and the tunnel serve.
func lost(t *testing.T) (*world, *Capability, transport) {
	t.Helper()
	w, s := newWorld(t, "ready")
	w.running = true
	held, err := settings.Held(w.document)
	if err != nil {
		t.Fatal(err)
	}
	return w, s, transport{
		Binding:             *w.binding,
		Revision:            held.Revision,
		ComputerGeneration:  held.Computer.Generation,
		ConnectorGeneration: held.Connector.Generation,
		RuntimeGeneration:   held.Connector.Runtime.RuntimeGeneration,
	}
}

// recovered is what a recovery answered.
type recovered struct {
	capabilityport.ConnectionAnswer
	Disposition string
}

func recovery(t *testing.T, s *Capability, original transport) recovered {
	t.Helper()
	return recoverOnce(t, s, nil, nil, original)
}

func recoverOnce(
	t *testing.T, s *Capability, observed func() bool, resumed func(context.Context) func() bool, original transport,
) recovered {
	t.Helper()
	answer, disposition := s.recover(context.Background(), original, observed, resumed)
	return recovered{answer, disposition}
}

// Only an exact, settled closure is followed by a new open.
func TestRecoveryRequiresAnExactSettledClosure(t *testing.T) {
	for closure, code := range map[string]string{
		"nothing":           string(domain.ErrConnectorStopUnconfirmed),
		"crossed":           string(domain.ErrConnectorStopUnconfirmed),
		"fail":              string(domain.ErrConnectorStopUnconfirmed),
		"pending_operation": "CONNECTOR_RECOVERY_PENDING_OPERATION",
		"operation_unknown": "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
		"authority_unknown": "CONNECTOR_RECOVERY_AUTHORITY_UNAVAILABLE",
		"unheard of":        "CONNECTOR_RECOVERY_UNAVAILABLE",
	} {
		w, s, original := lost(t)
		w.answers["close-session"] = closure
		result := recovery(t, s, original)
		if result.Status != connector.RecordUnknown || result.Code != code || w.called("open") {
			t.Fatal(closure, result.Status, result.Code, w.calls())
		}
	}
}

func TestARecoveryOpensFromTheOldBinding(t *testing.T) {
	w, s, original := lost(t)
	// The window says that Farol is connecting again from this.
	var during connector.Process
	w.hooks["open"] = func() { during = state(t, s) }
	result := recovery(t, s, original)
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
	for name, change := range map[string]func(*world, *transport, *func() bool){
		"another revision": func(_ *world, o *transport, _ *func() bool) { o.Revision++ },
		"another binding":  func(_ *world, o *transport, _ *func() bool) { o.Binding.RuntimeID = "other" },
		"another runtime": func(_ *world, o *transport, _ *func() bool) {
			o.RuntimeGeneration = strings.Repeat("0", 64)
		},
		"an expired observation": func(_ *world, _ *transport, observed *func() bool) {
			*observed = func() bool { return false }
		},
		"a held slot":        func(w *world, _ *transport, _ *func() bool) { w.claimed = true },
		"a held reservation": func(w *world, _ *transport, _ *func() bool) { w.reserved = true },
		"a Quit":             func(w *world, _ *transport, _ *func() bool) { w.closed = true },
		"a configuration":    func(w *world, _ *transport, _ *func() bool) { w.configuring = true },
	} {
		w, s, original := lost(t)
		var observed func() bool
		change(w, &original, &observed)
		result := recoverOnce(t, s, observed, nil, original)
		if result.Status != connector.RecordRefused || result.Code != string(domain.ErrConnectorAuthority) || len(w.calls()) != 0 {
			t.Fatal(name, result.Status, result.Code, w.calls())
		}
	}
}

// Sleep pauses a recovery only between the recorded stop and the new open.
func TestSleepPausesBetweenTheRecordedStopAndTheOpen(t *testing.T) {
	for resumes, want := range map[bool]connector.RecordStatus{
		true:  connector.RecordDone,
		false: connector.RecordUnknown,
	} {
		w, s, original := lost(t)
		awake := true
		w.hooks["close-session"] = func() { awake = false }
		paused := false
		result := recoverOnce(t, s, func() bool { return awake }, func(context.Context) func() bool {
			paused = w.called("stopped") && !w.called("open")
			if !resumes {
				return nil
			}
			return func() bool { return true }
		}, original)
		if result.Status != want || !paused || w.called("open") != resumes {
			t.Fatal(resumes, result.Status, result.Code, w.calls())
		}
	}
}

// The observation of a recovery decides up to the launch. Once the client is
// started the start goes to its recorded end, whatever expires meanwhile.
func TestAnObservationThatExpiresAfterTheLaunchKeepsTheSuccessor(t *testing.T) {
	for _, event := range []capabilityport.ConnectionEvent{capabilityport.ConnectionSuspended, capabilityport.ConnectionChanging, capabilityport.ConnectionStopping} {
		w, s, _ := lost(t)
		w.verdicts = repeated(connector.TransportExited, 1)
		w.hooks["start"] = func() { signal(t, s, event) }
		reports := observe(t, s)
		if len(reports) != 1 || reports[0].Code != codeRecovered {
			t.Fatal(event, reports, w.calls())
		}
		if runtime := w.runtime(t); runtime == nil || runtime.State != connector.RuntimeReady {
			t.Fatal(event, runtime, w.calls())
		}
		// Nobody has to stop it: it is supervised like any other.
		delete(w.hooks, "start")
		signal(t, s, capabilityport.ConnectionResumed)
		w.verdicts = repeated(connector.TransportHealthy, 1)
		observe(t, s)
		if samples(w) != 2 {
			t.Fatal(event, w.calls())
		}
	}
}

func TestAnObservationThatExpiresBeforeTheLaunchStartsNothing(t *testing.T) {
	for _, event := range []capabilityport.ConnectionEvent{capabilityport.ConnectionSuspended, capabilityport.ConnectionChanging, capabilityport.ConnectionStopping} {
		w, s, _ := lost(t)
		w.verdicts = repeated(connector.TransportExited, 1)
		w.hooks["preparing"] = func() { signal(t, s, event) }
		reports := observe(t, s)
		if len(reports) != 1 || reports[0].Code != string(domain.ErrConnectorAuthority) ||
			w.called("start") || w.runtime(t) != nil {
			t.Fatal(event, reports, w.calls())
		}
	}
}

func TestANewerStopOutranksARecovery(t *testing.T) {
	for _, step := range []string{"close-session", "stopped", "open"} {
		w, s, original := lost(t)
		w.hooks[step] = w.foreign
		result := recovery(t, s, original)
		if result.Code != string(domain.ErrConnectorStopUnconfirmed) || w.called("configure") {
			t.Fatal(step, result.Status, result.Code, w.calls())
		}
	}
}
