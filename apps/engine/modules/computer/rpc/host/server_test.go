package host

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"testing"

	"connectrpc.com/connect/v2"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/host"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

type served struct {
	t       *testing.T
	owner   *app.Service
	methods map[string]envelope.Method
	calls   int
}

// methodsOf are the desktop methods over owner, opened as boot does.
func methodsOf(t *testing.T, owner *app.Service) map[string]envelope.Method {
	t.Helper()
	server := connect.NewServer()
	New(owner).Register(server)
	opened, err := rpc.Bind(server, invocation.Name, computerv1connect.HostServicePushProcedure,
		computerv1connect.HostServiceEnterProcedure, computerv1connect.HostServiceLeaveProcedure)
	if err != nil {
		t.Fatal(err)
	}
	return Methods(opened)
}

func serve(t *testing.T) *served {
	owner := app.New(app.Dependencies{})
	return &served{t: t, owner: owner, methods: methodsOf(t, owner)}
}

// call asks one method under a fresh operation ID.
func (s *served) call(method, body string) *envelope.Outcome {
	s.t.Helper()
	s.calls++
	return s.under("op-"+strconv.Itoa(s.calls), method, body)
}

func (s *served) under(operation, method, body string) *envelope.Outcome {
	s.t.Helper()
	outcome, err := s.methods[method].Handle(context.Background(), envelope.Request{OperationID: operation, Body: json.RawMessage(body)})
	if err != nil || outcome == nil {
		s.t.Fatal(method, outcome, err)
	}
	return outcome
}

func (s *served) ok(method, body, answer string) {
	s.t.Helper()
	if got := s.call(method, body); got.Status != "ok" || string(got.Data) != answer {
		s.t.Fatal(method, got.Status, got.Code, string(got.Data))
	}
}

const quiet = `"quit":false,"update":false,"agent":false,"configuring":false,"fresh":false`

func TestThePushAndTheEntriesOverTheWire(t *testing.T) {
	s := serve(t)
	s.ok("computer.desktop.enter", `{"kind":"chatgpt-task","operationId":"task"}`, `{"admission":"closed"}`)
	s.ok("computer.desktop.facts", `{"counter":"7",`+quiet+`,"resources":{"executable":"/app/run","directory":"/app/code","pinned":false}}`, `{"applied":true}`)
	s.ok("computer.desktop.facts", `{"counter":"7",`+quiet+`}`, `{"applied":false}`)
	held, err := s.owner.Facts(context.Background(), app.FactsQuery{})
	if err != nil || held.Closed {
		t.Fatalf("%+v %v", held, err)
	}
	s.ok("computer.desktop.enter", `{"kind":"chatgpt-task","operationId":"task"}`, `{"admission":"entered"}`)
	s.ok("computer.desktop.enter", `{"kind":"chatgpt-task","operationId":"task"}`, `{"admission":"entered"}`)
	if got := s.call("computer.desktop.enter", `{"kind":"workspace-mutation","operationId":"task"}`); got.Status != "refused" || got.Code != "invalid_ingress_request" {
		t.Fatal("two kinds under one operation")
	}
	s.ok("computer.desktop.leave", `{"operationId":"task"}`, `{}`)
	s.ok("computer.desktop.leave", `{"operationId":"task"}`, `{}`)
	quieted, err := s.owner.Quiet(context.Background(), app.QuietCommand{})
	if err != nil || quieted.Release == nil {
		t.Fatal("still entered", err)
	}
	defer quieted.Release()
	s.ok("computer.desktop.enter", `{"kind":"codex-host-task","operationId":"next"}`, `{"admission":"busy"}`)
}

func TestAMalformedOrRepeatedRequestHasNoEffect(t *testing.T) {
	s := serve(t)
	for _, row := range [][2]string{
		{"computer.desktop.facts", `{"counter":"1"}`},
		{"computer.desktop.facts", `{"counter":"-1",` + quiet + `}`},
		{"computer.desktop.enter", `{"kind":"connector-task","operationId":"task"}`},
		{"computer.desktop.leave", `{}`},
		{"computer.desktop.leave", `{"operationId":"task","extra":true}`},
	} {
		if got := s.call(row[0], row[1]); got.Status == "ok" {
			t.Fatal("taken", row)
		}
	}
	if got := s.under("", "computer.desktop.leave", `{"operationId":"task"}`); got.Status == "ok" {
		t.Fatal("taken without an operation ID")
	}
	body := `{"counter":"1",` + quiet + `}`
	if got := s.under("same", "computer.desktop.facts", body); got.Status != "ok" {
		t.Fatal(got.Code)
	}
	again := s.under("same", "computer.desktop.facts", `{"counter":"2",`+quiet+`}`)
	if again.Status != "unknown" || again.Code != codeRepeated {
		t.Fatal(again.Status, again.Code)
	}
	s.ok("computer.desktop.facts", `{"counter":"2",`+quiet+`}`, `{"applied":true}`)
}

// Served in the order they were sent, none behind another.
func TestTheMethodsAreOrderedAndTheirBodiesClosed(t *testing.T) {
	methods := methodsOf(t, app.New(app.Dependencies{}))
	if len(methods) != 3 {
		t.Fatal(methods)
	}
	for name, method := range methods {
		if method.Concurrent || !wire.RequiresOperationID(name) {
			t.Fatal(name)
		}
	}
}

// The operation ID is spent by the call that carried it, though no owner was
// asked.
func TestACallerThatLeftReachesNoOwner(t *testing.T) {
	owner := app.New(app.Dependencies{})
	s := &served{t: t, owner: owner, methods: methodsOf(t, owner)}
	gone, leave := context.WithCancel(t.Context())
	leave()
	for method, body := range map[string]string{
		"computer.desktop.facts": `{"counter":"1",` + quiet + `}`,
		"computer.desktop.enter": `{"kind":"chatgpt-task","operationId":"task"}`,
		"computer.desktop.leave": `{"operationId":"task"}`,
	} {
		outcome, err := s.methods[method].Handle(gone, envelope.Request{OperationID: method, Body: json.RawMessage(body)})
		if outcome != nil || !errors.Is(err, context.Canceled) {
			t.Fatal(method, outcome, err)
		}
		if got := s.under(method, method, body); got.Status != "unknown" || got.Code != codeRepeated {
			t.Fatal(method, got.Status, got.Code)
		}
	}
	// The counter of the push that left is still newer, and no task was entered.
	s.ok("computer.desktop.facts", `{"counter":"1",`+quiet+`}`, `{"applied":true}`)
	held, err := owner.Facts(context.Background(), app.FactsQuery{})
	if err != nil || held.Task {
		t.Fatalf("an owner was reached: %+v %v", held, err)
	}
}

// Every group of methods has its own set of spent operation IDs.
func TestOneSetOfSpentOperationsPerGroup(t *testing.T) {
	claim, other := ledger(), ledger()
	if claim("op") != nil || claim("op") == nil || other("op") != nil {
		t.Fatal("not once per set")
	}
}
