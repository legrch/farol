package start

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// What an earlier run saved as running does not run. An automatic start that is
// refused for good takes it back, so the owner is offered Connect and not told
// that he is connected; a write that fails changes nothing about the refusal.
func TestARefusedAutomaticStartTakesBackTheSavedRuntime(t *testing.T) {
	const state = "connectors.secureMcp.runtime.state"
	for name, failing := range map[string]string{
		"written":            "",
		"a write that fails": "fail",
	} {
		w, first := newWorld(t, "stopped")
		if outcome := run(t, first, connector.StartByOwner); outcome.Status != connector.RecordDone || w.document.Text(state) != "ready" {
			t.Fatal(name, "nothing was saved as running:", outcome.Status, outcome.Code)
		}
		// The next lifetime: nothing runs, and a Stop of the last one is released.
		w.running, w.opened = false, nil
		w.answers["original-stop"], w.answers["stopped"] = "released", failing
		outcome := run(t, w.service(), connector.RepairAtLaunch)
		want := ""
		if failing != "" {
			want = "ready"
		}
		if outcome.Status != connector.RecordRefused || outcome.Code != string(domain.ErrConnectorStopUnconfirmed) ||
			len(w.opened) != 0 || w.document.Text(state) != want {
			t.Fatal(name, outcome.Status, outcome.Code, w.document.Text(state))
		}
	}
}

// The order against Stops is taken at admission, before the first effect: a Stop
// somebody else asks at any later moment refuses the preparation.
func TestANewerStopOutranksThePreparation(t *testing.T) {
	w, s := newWorld(t, "ready")
	w.running, w.stops = true, 4
	outcome := run(t, s, connector.RepairByOwner)
	// The repair's own Stop is counted.
	if outcome.Status != connector.RecordDone || w.prepared != (connector.StartRevision{
		Lifetime: "host",
		Stop:     5,
	}) {
		t.Fatal(outcome.Code, w.prepared)
	}
	for _, c := range []struct {
		document string
		command  connector.StartIntent
		steps    []string
	}{
		{"stopped", connector.StartByOwner, []string{"unconfirmed", "probe", "verify", "key", "open", "prepare"}},
		{"ready", connector.RepairByOwner, []string{"wait-stop", "close-session", "confirm-stop", "stopped", "probe", "open"}},
	} {
		for _, step := range c.steps {
			w, s := newWorld(t, c.document)
			w.running = c.command.Repairs()
			s.deps.Shipped = func() *tunnel.Executable {
				return &tunnel.Executable{
					Path:   "/shipped",
					SHA256: build,
				}
			}
			asked := false
			w.hooks[step] = func() { asked = true; w.foreign() }
			outcome := run(t, s, c.command)
			if !asked || outcome.Code != string(domain.ErrConnectorStopUnconfirmed) || w.called("configure") {
				t.Fatal(c.command, step, asked, outcome.Status, outcome.Code, w.calls())
			}
		}
	}
}
