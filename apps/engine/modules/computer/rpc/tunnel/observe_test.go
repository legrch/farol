package tunnel

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestAnObservationAsksForWhatItsBodyNames(t *testing.T) {
	for body, want := range map[string]any{
		`{}`: service.ObserveQuery{}, `{"next":true}`: service.ObserveQuery{Next: true}, `{"health":true,"next":false}`: service.ObserveQuery{Health: true},
		`{"polling":true}`: service.ObserveQuery{Polling: true},
		// The check stands for itself: nothing else of the body counts.
		`{"ready":"run","polling":true,"next":true,"health":true}`: service.CheckQuery{Runtime: "run"}, `{"ready":""}`: service.CheckQuery{},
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
	healthy := &recorder{checked: service.CheckResult{Evidence: true, Ready: true, Verdict: connector.TransportHealthy,
		Polling: &client.TunnelPolling{RuntimeGeneration: "run", Cycles: &count}}}
	answers(t, call(t, healthy, observe, `{"ready":"run"}`),
		`{`+still+`,"ready":true,"verdict":"healthy","polling":{"runtimeGeneration":"run","samples":{"cycles":"3"}}}`)
	unready := &recorder{checked: service.CheckResult{Verdict: connector.TransportUnreachable}}
	answers(t, call(t, unready, observe, `{"ready":"run"}`), `{`+still+`,"ready":false,"verdict":"unreachable"}`)
	for evidence, status := range map[bool]string{true: "unavailable", false: "refused"} {
		owner := &recorder{checked: service.CheckResult{Refused: "CONNECTOR_DOCTOR_FAILED", Evidence: evidence}}
		if out := call(t, owner, observe, `{"ready":"run"}`); out.Status != status || out.Code != "CONNECTOR_DOCTOR_FAILED" || out.Data != nil {
			t.Fatal(evidence, out)
		}
	}
}
