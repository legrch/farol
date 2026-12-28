package tunnel

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// recorder answers what it is told and remembers what it was asked.
type recorder struct {
	calls    []any
	probed   service.ProbeResult
	observed service.ObserveResult
	checked  service.CheckResult
	fails    error
}

func (r *recorder) Probe(_ context.Context, c service.ProbeCommand) (*service.ProbeResult, error) {
	r.calls = append(r.calls, c)
	return &r.probed, r.fails
}
func (r *recorder) Observe(_ context.Context, q service.ObserveQuery) (*service.ObserveResult, error) {
	r.calls = append(r.calls, q)
	return &r.observed, r.fails
}
func (r *recorder) Check(_ context.Context, q service.CheckQuery) (*service.CheckResult, error) {
	r.calls = append(r.calls, q)
	return &r.checked, r.fails
}

func served(_ *testing.T, owner *recorder) map[string]envelope.Method {
	return Adapter{Service: owner}.Methods()
}

func call(t *testing.T, owner *recorder, method, body string) *envelope.Outcome {
	t.Helper()
	out, err := served(t, owner)[method].Handle(t.Context(), envelope.Request{RequestID: "request", Body: json.RawMessage(body)})
	if err != nil || out == nil {
		t.Fatal(method, out, err)
	}
	return out
}

// answers checks the exact JSON of an answer.
func answers(t *testing.T, out *envelope.Outcome, want string) {
	t.Helper()
	if out.Status != "ok" || string(out.Data) != want {
		t.Fatalf("%s %s\n got %s\nwant %s", out.Status, out.Code, out.Data, want)
	}
}

const (
	probing   = "computer.tunnel.probe"
	observing = "computer.tunnel.observe"
	host      = `"host":{"root":"/root","home":"/home","temp":"/temp"}`
	// still is the state of a tunnel that never ran.
	still = `"state":{"running":false,"unresolved":false,"stops":"0","revision":"0"}`
)

// bodies is one admitted body of every method.
var bodies = map[string]string{probing: `{` + host + `,"executablePath":"/picked"}`, observing: `{}`}

// The desktop can read the client and probe a file. Nothing it sends configures,
// starts or stops one.
func TestTheDesktopStartsAndStopsNoClient(t *testing.T) {
	methods := served(t, &recorder{})
	if len(methods) != len(bodies) {
		t.Fatal(len(methods))
	}
	for name, method := range methods {
		if bodies[name] == "" || wire.RequiresOperationID(name) || method.Concurrent != (name == observing) || method.PeerGone != nil {
			t.Error(name, method.Concurrent)
		}
	}
}

func TestOnlyAReadOfItsShapeReachesTheOwner(t *testing.T) {
	owner := &recorder{}
	methods := served(t, owner)
	for name, body := range bodies {
		for _, request := range []envelope.Request{{Body: json.RawMessage(`{"more":1}`)}, {Body: json.RawMessage(body), OperationID: "operation"}} {
			out, err := methods[name].Handle(t.Context(), request)
			if err != nil || out.Status != "refused" || out.Code != "invalid_ingress_request" {
				t.Error(name, out, err)
			}
		}
	}
	if out := call(t, owner, probing, `{}`); out.Status != "refused" || out.Code != "invalid_ingress_request" || len(owner.calls) != 0 {
		t.Fatal(out, owner.calls)
	}
}

// What the owner fails with is no refusal: the outcome is then not known.
func TestAFailureIsNoAnswer(t *testing.T) {
	lost := errors.New("lost")
	for name, body := range map[string]string{probing: bodies[probing], observing: `{"next":true}`, observing + " ": `{"ready":"run"}`} {
		method := probing
		if name != probing {
			method = observing
		}
		out, err := served(t, &recorder{fails: lost})[method].Handle(t.Context(), envelope.Request{Body: json.RawMessage(body)})
		if out != nil || !errors.Is(err, lost) {
			t.Fatal(name, out, err)
		}
	}
}

func TestAProbeNamesItsHostAndWhatThePickCameFrom(t *testing.T) {
	at := service.Host{Root: "/root", Home: "/home", Temp: "/temp"}
	for body, want := range map[string]*client.TunnelExecutable{
		"": nil, `,"expectedPath":"/client","expectedSha256":"digest"`: {Path: "/client", SHA256: "digest"},
		`,"expectedPath":"/client"`: {Path: "/client"}, `,"expectedSha256":"digest"`: {SHA256: "digest"},
	} {
		owner := &recorder{probed: service.ProbeResult{Job: 18446744073709551615}}
		answers(t, call(t, owner, probing, `{`+host+`,"executablePath":"/picked"`+body+`}`), `{"job":"18446744073709551615"}`)
		got := owner.calls[0].(service.ProbeCommand)
		if got.Host != at || got.Selection.Path != "/picked" || (got.Selection.Expected == nil) != (want == nil) || want != nil && *got.Selection.Expected != *want {
			t.Fatal(body, got)
		}
	}
	refused := &recorder{probed: service.ProbeResult{Refused: "CONNECTOR_STOP_REQUIRED"}}
	if out := call(t, refused, probing, bodies[probing]); out.Status != "refused" || out.Code != "CONNECTOR_STOP_REQUIRED" || out.Data != nil {
		t.Fatal(out)
	}
}

func TestAnObservationAsksForWhatItsBodyNames(t *testing.T) {
	for body, want := range map[string]any{
		`{}`: service.ObserveQuery{}, `{"next":true}`: service.ObserveQuery{Next: true}, `{"health":true,"next":false}`: service.ObserveQuery{Health: true},
		`{"polling":true}`: service.ObserveQuery{Polling: true},
		// The check stands for itself: nothing else of the body counts.
		`{"ready":"run","polling":true,"next":true,"health":true}`: service.CheckQuery{Runtime: "run"}, `{"ready":""}`: service.CheckQuery{},
	} {
		owner := &recorder{}
		owner.checked.Verdict = connector.TransportHealthy
		if call(t, owner, observing, body); len(owner.calls) != 1 || owner.calls[0] != want {
			t.Fatal(body, owner.calls)
		}
	}
}

func TestAStateIsSpelledWithItsExit(t *testing.T) {
	code, large := 7, 1<<40
	for want, state := range map[string]service.Snapshot{
		`{` + still + `}`: {},
		`{"state":{"running":true,"unresolved":true,"runtimeGeneration":"run","stops":"2","revision":"3"}}`: {
			TunnelState: client.TunnelState{Running: true, Unresolved: true, RuntimeGeneration: "run"}, Stops: 2, Revision: 3},
		`{"state":{"running":false,"unresolved":false,"exit":{"exited":true,"code":7},"stops":"0","revision":"0"}}`: {
			TunnelState: client.TunnelState{Exit: &client.TunnelExit{Exited: true, Code: &code}}},
		// A code that cannot be one is left out.
		`{"state":{"running":false,"unresolved":false,"exit":{"exited":true,"signal":"SIGKILL"},"stops":"0","revision":"0"}}`: {
			TunnelState: client.TunnelState{Exit: &client.TunnelExit{Exited: true, Code: &large, Signal: "SIGKILL"}}},
	} {
		answers(t, call(t, &recorder{observed: service.ObserveResult{State: state}}, observing, `{}`), want)
	}
}

func TestTheNextItemIsSpelled(t *testing.T) {
	code := 7
	for want, seen := range map[string]service.ObserveResult{
		`"done":{"job":"1","status":"ok","canonicalPath":"/client","sha256":"digest","version":"1.0.0"}`: {Done: &service.Done{Job: 1, End: service.EndOK,
			Probed: client.TunnelProbed{Executable: client.TunnelExecutable{Path: "/client", SHA256: "digest"}, Version: "1.0.0"}}},
		`"done":{"job":"2","status":"refused","code":"CONNECTOR_STOP_REQUIRED"}`: {Done: &service.Done{Job: 2, End: service.EndRefused, Code: "CONNECTOR_STOP_REQUIRED"}},
		`"done":{"job":"3","status":"failed","code":"CONNECTOR_DOCTOR_FAILED"}`:  {Done: &service.Done{Job: 3, End: service.EndFailed, Code: "CONNECTOR_DOCTOR_FAILED"}},
		`"done":{"job":"4","status":"unknown"}`:                                  {Done: &service.Done{Job: 4, End: service.EndUnknown}},
		`"report":{"source":"connector-tunnel","event":"exit","code":"CONNECTOR_TUNNEL_EXIT","state":"observed","phase":"active","runtimeGeneration":"generation","exitCode":7,"forced":false}`: {
			Report: &client.TunnelReport{Source: client.TunnelClientSource, Event: "exit", Code: "CONNECTOR_TUNNEL_EXIT", Phase: client.TunnelActive, RuntimeGeneration: "generation", ExitCode: &code}},
		`"report":{"source":"connector-anchor","event":"cleanup-unknown","code":"CONNECTOR_STOP_UNCONFIRMED","state":"outcome_unknown","phase":"closing","runtimeGeneration":"generation","signal":"SIGKILL","forced":true}`: {
			Report: &client.TunnelReport{Source: client.TunnelAnchorSource, Event: "cleanup-unknown", Code: "CONNECTOR_STOP_UNCONFIRMED", Unknown: true, Phase: client.TunnelClosing, RuntimeGeneration: "generation", Signal: "SIGKILL", Forced: true}},
	} {
		answers(t, call(t, &recorder{observed: seen}, observing, `{"next":true}`), `{`+still+`,`+want+`}`)
	}
}

// A refusal with evidence is what the sample found; one without it says nothing
// about the runtime.
func TestACheckKeepsItsTwoRefusals(t *testing.T) {
	count := uint64(3)
	healthy := &recorder{checked: service.CheckResult{Evidence: true, Ready: true, Verdict: connector.TransportHealthy,
		Polling: &client.TunnelPolling{RuntimeGeneration: "run", Cycles: &count}}}
	answers(t, call(t, healthy, observing, `{"ready":"run"}`),
		`{`+still+`,"ready":true,"verdict":"healthy","polling":{"runtimeGeneration":"run","samples":{"cycles":"3"}}}`)
	unready := &recorder{checked: service.CheckResult{Verdict: connector.TransportUnreachable}}
	answers(t, call(t, unready, observing, `{"ready":"run"}`), `{`+still+`,"ready":false,"verdict":"unreachable"}`)
	for evidence, status := range map[bool]string{true: "unavailable", false: "refused"} {
		owner := &recorder{checked: service.CheckResult{Refused: "CONNECTOR_DOCTOR_FAILED", Evidence: evidence}}
		if out := call(t, owner, observing, `{"ready":"run"}`); out.Status != status || out.Code != "CONNECTOR_DOCTOR_FAILED" || out.Data != nil {
			t.Fatal(evidence, out)
		}
	}
}
