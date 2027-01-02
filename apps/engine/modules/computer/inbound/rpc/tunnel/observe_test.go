package tunnel

import (
	"testing"

	tunnelsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

func TestAnObservationAsksForWhatItsBodyNames(t *testing.T) {
	for body, want := range map[string]any{
		`{}`:                           tunnelsvc.ObserveTunnelCommand{},
		`{"next":true}`:                tunnelsvc.ObserveTunnelCommand{Next: true},
		`{"health":true,"next":false}`: tunnelsvc.ObserveTunnelCommand{Health: true},
		`{"polling":true}`:             tunnelsvc.ObserveTunnelCommand{Polling: true},
		// The check stands for itself: nothing else of the body counts.
		`{"ready":"run","polling":true,"next":true,"health":true}`: asked("run"),
		`{"ready":""}`: asked(""),
	} {
		owner := &recorder{}
		owner.checked.Verdict = connector.TransportHealthy
		if call(t, owner, observe, body); len(owner.calls) != 1 || owner.calls[0] != want {
			t.Fatal(body, owner.calls)
		}
	}
}

// A refusal with evidence is what the sample found; one without it says nothing
// about the runtime.
func TestACheckKeepsItsTwoRefusals(t *testing.T) {
	count := uint64(3)
	healthy := &recorder{checked: tunnel.Check{
		Evidence: true,
		Ready:    true,
		Verdict:  connector.TransportHealthy,
		Polling: &tunnel.Polling{
			RuntimeGeneration: "run",
			Cycles:            &count,
		},
	}}
	answers(t, call(t, healthy, observe, `{"ready":"run"}`),
		`{`+still+`,"ready":true,"verdict":"healthy","polling":{"runtimeGeneration":"run","samples":{"cycles":"3"}}}`)
	unready := &recorder{checked: tunnel.Check{Verdict: connector.TransportUnreachable}}
	answers(t, call(t, unready, observe, `{"ready":"run"}`), `{`+still+`,"ready":false,"verdict":"unreachable"}`)
	for evidence, status := range map[bool]string{
		true:  "unavailable",
		false: "refused",
	} {
		owner := &recorder{checked: tunnel.Check{
			Refused:  "CONNECTOR_DOCTOR_FAILED",
			Evidence: evidence,
		}}
		if out := call(t, owner, observe, `{"ready":"run"}`); out.Status != status || out.Code != "CONNECTOR_DOCTOR_FAILED" || out.Data != nil {
			t.Fatal(evidence, out)
		}
	}
}
