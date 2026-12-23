package start

import (
	"context"
	"strings"
	"testing"

	connector "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/modules/computer/domain/settings"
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
	result, err := s.Recover(context.Background(), command)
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
	result := recovery(t, s, RecoverCommand{Original: original})
	if result.Status != Done || result.Disposition != "settled" {
		t.Fatal(result.Status, result.Code)
	}
	if from := w.opened[0].RecoveryFrom; from == nil || *from != original.Binding {
		t.Fatal(from)
	}
}

func TestARecoveryOfSomethingElseTouchesNothing(t *testing.T) {
	for name, change := range map[string]func(*world, *Transport, *RecoverCommand){
		"another revision": func(_ *world, o *Transport, _ *RecoverCommand) { o.Revision++ },
		"another binding":  func(_ *world, o *Transport, _ *RecoverCommand) { o.Binding.RuntimeID = "other" },
		"another runtime": func(_ *world, o *Transport, _ *RecoverCommand) {
			o.RuntimeGeneration = strings.Repeat("0", 64)
		},
		"an expired observation": func(_ *world, _ *Transport, c *RecoverCommand) {
			c.Observed = func() bool { return false }
		},
		"a held slot":        func(w *world, _ *Transport, _ *RecoverCommand) { w.claimed = true },
		"a held reservation": func(w *world, _ *Transport, _ *RecoverCommand) { w.reserved = true },
		"a Quit":             func(w *world, _ *Transport, _ *RecoverCommand) { w.closed = true },
		"an agent turn":      func(w *world, _ *Transport, _ *RecoverCommand) { w.agent = true },
		"a configuration":    func(w *world, _ *Transport, _ *RecoverCommand) { w.configuring = true },
	} {
		w, s, original := lost(t)
		command := RecoverCommand{}
		change(w, &original, &command)
		command.Original = original
		result := recovery(t, s, command)
		if result.Status != Refused || result.Code != string(connector.RefusedAuthority) || len(w.calls()) != 0 {
			t.Fatal(name, result.Status, result.Code, w.calls())
		}
	}
}

// Sleep pauses a recovery only between the recorded stop and the new open.
func TestSleepPausesBetweenTheRecordedStopAndTheOpen(t *testing.T) {
	for resumes, want := range map[bool]Status{true: Done, false: Unknown} {
		w, s, original := lost(t)
		awake := true
		w.hooks["close-session"] = func() { awake = false }
		paused := false
		result := recovery(t, s, RecoverCommand{Original: original, Observed: func() bool { return awake },
			Resumed: func(context.Context) func() bool {
				paused = w.called("stopped") && !w.called("open")
				if !resumes {
					return nil
				}
				return func() bool { return true }
			}})
		if result.Status != want || !paused || w.called("open") != resumes {
			t.Fatal(resumes, result.Status, result.Code, w.calls())
		}
	}
}
