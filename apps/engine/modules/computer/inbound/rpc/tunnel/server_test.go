package tunnel

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	tunnelsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// recorder answers what it is told and remembers what it was asked.
type recorder struct {
	calls    []any
	probed   tunnelsvc.ProbeTunnelResult
	observed tunnelsvc.ObserveTunnelResult
	checked  tunnel.Check
	fails    error
}

func (r *recorder) ProbeTunnel(_ context.Context, c tunnelsvc.ProbeTunnelCommand) (*tunnelsvc.ProbeTunnelResult, error) {
	r.calls = append(r.calls, c)
	return &r.probed, r.fails
}
func (r *recorder) ObserveTunnel(_ context.Context, cmd tunnelsvc.ObserveTunnelCommand) (*tunnelsvc.ObserveTunnelResult, error) {
	r.calls = append(r.calls, cmd)
	return &r.observed, r.fails
}

// asked is the runtime a check was asked about.
type asked string

func (r *recorder) Check(_ context.Context, runtime string) (*tunnel.Check, error) {
	r.calls = append(r.calls, asked(runtime))
	return &r.checked, r.fails
}

// served are the methods over owner, opened as boot does.
func served(t *testing.T, owner *recorder) map[string]envelope.Method {
	t.Helper()
	server := connect.NewServer()
	New(owner, owner).Register(server)
	opened, err := rpc.Bind(server, invocation.Name,
		computerv1connect.TunnelServiceProbeProcedure, computerv1connect.TunnelServiceObserveProcedure)
	if err != nil {
		t.Fatal(err)
	}
	return Methods(opened)
}

func call(t *testing.T, owner *recorder, method, body string) *envelope.Outcome {
	t.Helper()
	out, err := served(t, owner)[method].Handle(t.Context(), envelope.Request{
		RequestID: "request",
		Body:      json.RawMessage(body),
	})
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
	probe   = "computer.tunnel.probe"
	observe = "computer.tunnel.observe"
	host    = `"host":{"root":"/root","home":"/home","temp":"/temp"}`
	// still is the state of a tunnel that never ran.
	still = `"state":{"running":false,"unresolved":false,"stops":"0","revision":"0"}`
)

// bodies is one admitted body of every method.
var bodies = map[string]string{
	probe:   `{` + host + `,"executablePath":"/picked"}`,
	observe: `{}`,
}

// The desktop can read the client and probe a file. Nothing it sends configures,
// starts or stops one.
func TestTheDesktopStartsAndStopsNoClient(t *testing.T) {
	methods := served(t, &recorder{})
	if len(methods) != len(bodies) {
		t.Fatal(len(methods))
	}
	for name, method := range methods {
		if bodies[name] == "" || wire.RequiresOperationID(name) || method.Concurrent != (name == observe) || method.PeerGone != nil {
			t.Error(name, method.Concurrent)
		}
	}
}

func TestOnlyAReadOfItsShapeReachesTheOwner(t *testing.T) {
	owner := &recorder{}
	methods := served(t, owner)
	for name, body := range bodies {
		for _, request := range []envelope.Request{{Body: json.RawMessage(`{"more":1}`)}, {
			Body:        json.RawMessage(body),
			OperationID: "operation",
		}} {
			out, err := methods[name].Handle(t.Context(), request)
			if err != nil || out.Status != "refused" || out.Code != "invalid_ingress_request" {
				t.Error(name, out, err)
			}
		}
	}
	if out := call(t, owner, probe, `{}`); out.Status != "refused" || out.Code != "invalid_ingress_request" || len(owner.calls) != 0 {
		t.Fatal(out, owner.calls)
	}
}

// What the owner fails with is no refusal: the outcome is then not known.
func TestAFailureIsNoAnswer(t *testing.T) {
	lost := errors.New("lost")
	for _, asked := range [][2]string{{probe, bodies[probe]}, {observe, `{"next":true}`}, {observe, `{"ready":"run"}`}} {
		out, err := served(t, &recorder{fails: lost})[asked[0]].Handle(t.Context(), envelope.Request{Body: json.RawMessage(asked[1])})
		if out != nil || !errors.Is(err, lost) {
			t.Fatal(asked, out, err)
		}
	}
}

func TestACallerThatLeftReachesNoOwner(t *testing.T) {
	gone, leave := context.WithCancel(t.Context())
	leave()
	owner := &recorder{}
	methods := served(t, owner)
	for name, body := range map[string]string{
		probe:   bodies[probe],
		observe: `{"next":true}`,
	} {
		out, err := methods[name].Handle(gone, envelope.Request{Body: json.RawMessage(body)})
		if out != nil || !errors.Is(err, context.Canceled) || len(owner.calls) != 0 {
			t.Fatal(name, out, err, owner.calls)
		}
	}
}
