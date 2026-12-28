package delegation

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strconv"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/gen/task/v1/taskv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/pkg/ipc"
	desktopserver "github.com/legrch/farol/pkg/server"
	"github.com/legrch/netgex/rpc"
)

// opened are the methods of the server over turns, opened as boot does.
func opened(t *testing.T, turns Turns) map[string]envelope.Method {
	t.Helper()
	server := connect.NewServer()
	New(turns).Register(server)
	methods, err := rpc.Bind(server, invocation.Name,
		taskv1connect.DelegationServiceResolveProcedure, taskv1connect.DelegationServiceCreateProcedure,
		taskv1connect.DelegationServiceContinueProcedure, taskv1connect.DelegationServiceResumeProcedure,
		taskv1connect.DelegationServiceMessageProcedure, taskv1connect.DelegationServiceObserveProcedure,
		taskv1connect.DelegationServiceStatusProcedure, taskv1connect.DelegationServiceResultProcedure,
		taskv1connect.DelegationServiceOperationProcedure, taskv1connect.DelegationServiceObservationProcedure)
	if err != nil {
		t.Fatal(err)
	}
	return Methods(methods)
}

// routedBody is body as a request to the turn behind handle.
func routedBody(name, handle, body string) string {
	switch name {
	case "task.resolve", "task.observe":
		return `{"handleId":"` + handle + `"}`
	case "task.create", "task.continue", "task.resume", "task.message":
		deadline := strconv.FormatInt(time.Now().Add(20*time.Second).UnixMilli(), 10)
		return `{"handleId":"` + handle + `","deadlineMillis":"` + deadline + `","request":` + body + `}`
	}
	return `{"handleId":"` + handle + `","request":` + body + `}`
}

// routed are the methods over g alone, each of which takes the inner request.
func routed(t *testing.T, g *Ingress) map[string]envelope.Method {
	t.Helper()
	surface, err := NewSurface[string](&surfaceTestProfile{ingress: g}, map[string]*Ingress{})
	if err != nil {
		t.Fatal(err)
	}
	h, err := surface.SelectCodex(context.Background(), "turn")
	if err != nil {
		t.Fatal(err)
	}
	methods := opened(t, surface)
	for name, method := range methods {
		handle := method.Handle
		method.Handle = func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
			r.Body = json.RawMessage(routedBody(name, h.HandleId, string(r.Body)))
			return handle(ctx, r)
		}
		methods[name] = method
	}
	return methods
}

// answers holds an outcome to its status and its exact members.
func answers(t *testing.T, out *envelope.Outcome, status, want string) {
	t.Helper()
	var got, wanted any
	if out.Status != status || json.Unmarshal(out.Data, &got) != nil || json.Unmarshal([]byte(want), &wanted) != nil || !reflect.DeepEqual(got, wanted) {
		t.Fatalf("%s %s %s", out.Status, out.Code, out.Data)
	}
}

// started is a fixture whose task was created, with the methods of its turn.
func started(t *testing.T, provider task.Provider) (*delegationTestFixture, map[string]envelope.Method) {
	t.Helper()
	f := delegationTestSetup(t, provider)
	methods := routed(t, delegationTestNew(t, f.selected(t, 1)))
	if out := delegationTestCall(t, methods, "task.create", "create", `{"message":"first"}`); out.Status != "ok" {
		t.Fatal(out.Status, out.Code)
	}
	return f, methods
}

// followed is started after its dispatch ended, with the methods of the next turn.
func followed(t *testing.T, provider task.Provider) (*delegationTestFixture, map[string]envelope.Method) {
	t.Helper()
	f, methods := started(t, provider)
	if out := delegationTestCall(t, methods, "task.observe", "", "{}"); out.Status != "ok" {
		t.Fatal(out.Status, out.Code)
	}
	return f, routed(t, delegationTestNew(t, f.selected(t, 2)))
}

const (
	bindingJSON = `{"provider":"codex","profileId":"profile","hostId":"host","projectId":"project","workspaceId":"workspace",
		"project":{"path":"/fixture/project","device":"1","inode":"2","gitCommonDirectory":"/fixture/project/.git"},
		"writer":{"path":"/fixture/writer","device":"3","inode":"4","gitCommonDirectory":"/fixture/project/.git"},
		"modelAlias":"alias","model":"model","effort":"high","configDigest":"digest"}`
	firstTurnJSON = `{"threadId":"thread","turnId":"turn-1"}`
)

// untouched fails the test when a call reaches it.
type untouched struct{ t *testing.T }

func (u untouched) turn(context.Context, string) (*Ingress, error) {
	u.t.Error("a turn was looked for")
	return nil, errRequest
}
func (u untouched) effect(context.Context, string, string) (*Ingress, context.Context, context.CancelFunc, error) {
	u.t.Error("an effect was begun")
	return nil, nil, nil, errRequest
}

func TestACallThatEndedBeforeItsMethodReachesNoTurn(t *testing.T) {
	left, leave := context.WithCancel(context.Background())
	leave()
	for name, method := range opened(t, untouched{t}) {
		operation, body := "", `{}`
		switch name {
		case "task.create":
			operation, body = "operation", `{"message":"x"}`
		case "task.continue", "task.resume", "task.message":
			operation, body = "operation", `{"dispatchId":"create","message":"x"}`
		case "task.status", "task.result", "task.observation.read":
			body = `{"dispatchId":"create"}`
		case "task.operation.status":
			body = `{"operationId":"create"}`
		}
		out, err := method.Handle(left, envelope.Request{RequestID: "request", OperationID: operation, Body: json.RawMessage(routedBody(name, "handle", body))})
		if err != nil || out.Status != "unknown" || out.Code != "TASK_REQUEST_CANCELLED" || out.Data != nil {
			t.Fatal(name, out, err)
		}
	}
}

func TestNoMethodRunsBesideAnotherCall(t *testing.T) {
	methods := opened(t, untouched{t})
	if len(methods) != 10 {
		t.Fatal("method set changed", len(methods))
	}
	for name, method := range methods {
		if method.Concurrent || method.Shared || method.Settles || method.PeerGone != nil || method.AfterReply != nil || method.Lane.Name != "" {
			t.Fatal(name, method)
		}
	}
}

func delegationTestCall(t *testing.T, methods map[string]envelope.Method, name, operation, body string) *envelope.Outcome {
	t.Helper()
	out, err := methods[name].Handle(context.Background(), envelope.Request{RequestID: "request", OperationID: operation, Body: json.RawMessage(body)})
	if err != nil || out == nil {
		t.Fatal(name, out, err)
	}
	return out
}

func delegationTestData(t *testing.T, out *envelope.Outcome, shape string, value any) {
	t.Helper()
	if out.Status != "ok" || wire.Validate(shape, out.Data) != nil || json.Unmarshal(out.Data, value) != nil {
		t.Fatal(shape, out.Status, out.Code, string(out.Data))
	}
}

func TestMethodsRouteEachNameToItsOperation(t *testing.T) {
	f := delegationTestSetup(t, task.Codex)
	methods := routed(t, delegationTestNew(t, f.selected(t, 1)))
	if len(methods) != 10 {
		t.Fatal("method set changed", len(methods))
	}
	var resolution wire.TaskResolution
	delegationTestData(t, delegationTestCall(t, methods, "task.resolve", "", "{}"), "TaskResolution", &resolution)
	var mutation wire.TaskMutation
	delegationTestData(t, delegationTestCall(t, methods, "task.create", "create", `{"message":"first"}`), "TaskMutation", &mutation)
	delegationTestData(t, delegationTestCall(t, methods, "task.message", "steer", `{"dispatchId":"create","message":"adjust"}`), "TaskMutation", &mutation)
	var status wire.TaskStatus
	delegationTestData(t, delegationTestCall(t, methods, "task.observe", "", "{}"), "TaskStatus", &status)
	var dispatch wire.TaskDispatch
	delegationTestData(t, delegationTestCall(t, methods, "task.result", "", `{"dispatchId":"create"}`), "TaskDispatch", &dispatch)
	if dispatch.Text != "result 1" {
		t.Fatal(dispatch)
	}
	dispatch = wire.TaskDispatch{}
	delegationTestData(t, delegationTestCall(t, methods, "task.status", "", `{"dispatchId":"create"}`), "TaskDispatch", &dispatch)
	if dispatch.Text != "" || !dispatch.Retained {
		t.Fatal("status disclosed the result", dispatch)
	}
	var operation wire.TaskOperation
	delegationTestData(t, delegationTestCall(t, methods, "task.operation.status", "", `{"operationId":"create"}`), "TaskOperation", &operation)
	if operation.OperationId != "create" {
		t.Fatal(operation)
	}
	var observation wire.TaskObservation
	delegationTestData(t, delegationTestCall(t, methods, "task.observation.read", "", `{"dispatchId":"create"}`), "TaskObservation", &observation)
	if observation.Result != "" || observation.DispatchId != "create" {
		t.Fatal(observation)
	}
	delegationTestData(t, delegationTestCall(t, methods, "task.observation.read", "", `{"dispatchId":"create","limit":1,"includeResult":true}`), "TaskObservation", &observation)
	if observation.Result != "result 1" {
		t.Fatal("includeResult lost", observation)
	}
	delegationTestData(t, delegationTestCall(t, methods, "task.observation.read", "", `{"dispatchId":"create","cursor":{"streamId":"other","generation":"0","sequence":"0"}}`), "TaskObservation", &observation)
	if !observation.Gap {
		t.Fatal("cursor stream lost", observation)
	}
	for _, cursor := range []string{`{"streamId":"","generation":"1","sequence":"0"}`, `{"streamId":"","generation":"0","sequence":"1"}`} {
		if out := delegationTestCall(t, methods, "task.observation.read", "", `{"dispatchId":"create","cursor":`+cursor+`}`); out.Status != "refused" || out.Code != "TASK_INPUT_INVALID" {
			t.Fatal("cursor number lost", cursor, out)
		}
	}
	next := routed(t, delegationTestNew(t, f.selected(t, 2)))
	delegationTestData(t, delegationTestCall(t, next, "task.continue", "follow", `{"dispatchId":"create","message":"second"}`), "TaskMutation", &mutation)
	var actions []task.Action
	for _, d := range f.provider.dispatched {
		actions = append(actions, d.Intent.Action)
	}
	if fmt.Sprint(actions) != "[create message continue]" {
		t.Fatal(actions)
	}
	// Claude alone resumes, so Codex must refuse rather than continue.
	if out := delegationTestCall(t, next, "task.resume", "resume", `{"dispatchId":"follow","message":"third"}`); out.Status == "ok" || len(f.provider.dispatched) != 3 {
		t.Fatal("resume became another action", out)
	}
}

func TestMethodsRefuseBadIdentityAndShapeBeforeTheFacade(t *testing.T) {
	f := delegationTestSetup(t, task.Codex)
	methods := routed(t, delegationTestNew(t, f.selected(t, 1)))
	for _, sample := range []struct{ name, operation, body string }{
		{"task.create", "", `{"message":"x"}`},
		{"task.resolve", "forbidden", `{}`},
		{"task.create", "create", `{"message":"x","model":"other"}`},
		{"task.create", "create", `{"message":"x","message":"y"}`},
		{"task.status", "", `{}`},
		{"task.observation.read", "", `{"dispatchId":"create","limit":33}`},
	} {
		out := delegationTestCall(t, methods, sample.name, sample.operation, sample.body)
		if out.Status != "refused" || out.Code != "invalid_ingress_request" {
			t.Fatal(sample, out)
		}
	}
	if len(f.provider.dispatched) != 0 {
		t.Fatal("refused request reached the provider")
	}
	unavailable := routed(t, delegationTestNew(t, Selected{Parent: f.parent}))
	if out := delegationTestCall(t, unavailable, "task.resolve", "", "{}"); out.Status != "unavailable" || out.Code != "TASK_UNAVAILABLE" {
		t.Fatal(out)
	}
}

// delegationTestFramed serves the methods over real framed pipes, so a test
// reads the status a desktop peer reads.
func delegationTestFramed(t *testing.T, methods map[string]envelope.Method) func(method, operation, body string) wire.Outcome {
	t.Helper()
	server, err := desktopserver.New(desktopserver.Config{BuildID: "delegation-fixture", ProfileID: "profile", Generation: "backend", Methods: methods})
	if err != nil {
		t.Fatal(err)
	}
	input, send := io.Pipe()
	receive, output := io.Pipe()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	done := make(chan error, 1)
	go func() { done <- server.Serve(ctx, input, output) }()
	t.Cleanup(func() {
		cancel()
		send.Close()
		receive.Close()
		<-done
	})
	sequence := 0
	call := func(method, operation, body string) wire.Outcome {
		t.Helper()
		sequence++
		request := wire.Request{Jsonrpc: "2.0", Id: fmt.Sprintf("desktop-call:c0000000-0000-4000-8000-000000000001:%d", sequence), Method: method, Params: wire.Call{Body: json.RawMessage(body)}}
		if method != "core.handshake" {
			request.Params.Context = &wire.Context{ProfileId: "profile", BackendGeneration: "backend"}
		}
		if operation != "" {
			request.Params.OperationId = &operation
		}
		raw, err := json.Marshal(request)
		if err != nil || ipc.WriteFrame(send, raw) != nil {
			t.Fatal("write", method, err)
		}
		raw, err = ipc.ReadFrame(receive)
		var response wire.Response
		if err != nil || wire.Validate("Response", raw) != nil || json.Unmarshal(raw, &response) != nil || response.Result == nil {
			t.Fatal("read", method, err, string(raw))
		}
		return *response.Result
	}
	if out := call("core.handshake", "", `{"protocolMajor":2,"protocolMinor":0,"buildId":"delegation-fixture","profileId":"profile"}`); out.Status != "ok" {
		t.Fatal("handshake", out)
	}
	return call
}

// The provider has answered and the journal holds its receipt, so the effect
// happened. A parent that left meanwhile gets no receipt, and never "refused".
func TestFramedWithdrawalAfterTheEffectIsUnknownNotRefused(t *testing.T) {
	for _, sample := range []struct {
		name     string
		provider task.Provider
		method   string
		body     string
		epoch    uint64
		observe  bool
	}{
		{"codex create", task.Codex, "task.create", `{"message":"first"}`, 1, false},
		{"claude create", task.Claude, "task.create", `{"message":"first"}`, 1, false},
		{"codex message", task.Codex, "task.message", `{"dispatchId":"create","message":"adjust"}`, 1, false},
		{"codex continue", task.Codex, "task.continue", `{"dispatchId":"create","message":"next"}`, 2, true},
		{"claude resume", task.Claude, "task.resume", `{"dispatchId":"create","message":"next"}`, 2, true},
	} {
		for _, window := range []string{"dispatch", "finish"} {
			t.Run(sample.name+"/"+window, func(t *testing.T) {
				f := delegationTestSetup(t, sample.provider)
				ingress := delegationTestNew(t, f.selected(t, 1))
				operation := "create"
				if sample.method != "task.create" {
					operation = "follow"
					if _, err := ingress.Create(context.Background(), "create", CreateRequest{Message: "first"}); err != nil {
						t.Fatal(err)
					}
					if sample.observe {
						if _, err := ingress.Observe(context.Background()); err != nil {
							t.Fatal(err)
						}
						ingress = delegationTestNew(t, f.selected(t, sample.epoch))
					}
				}
				call := delegationTestFramed(t, routed(t, ingress))
				sends := len(f.provider.dispatched)
				withdraw := func() { f.provider.withdrawn = true }
				if window == "dispatch" {
					f.provider.afterDispatch = withdraw
				} else {
					f.journal.afterFinish = withdraw
				}
				out := call(sample.method, operation, sample.body)
				var mutation wire.TaskMutation
				if out.Status != "unknown" || json.Unmarshal(out.Data, &mutation) != nil {
					code := ""
					if out.Code != nil {
						code = *out.Code
					}
					t.Fatalf("completed effect reported as %s %q %s", out.Status, code, out.Data)
				}
				if mutation.OperationId != operation || mutation.Receipt.State != "outcome_unknown" || mutation.Receipt.Reference != (wire.TaskReference{}) || mutation.Receipt.Lifecycle != nil {
					t.Fatalf("withdrawn parent received the receipt: %s", out.Data)
				}
				retained := call("task.operation.status", "", `{"operationId":"`+operation+`"}`)
				var query wire.TaskOperation
				if retained.Status != "ok" || json.Unmarshal(retained.Data, &query) != nil || query.Receipt.State != "known" || query.Receipt.Reference.ThreadId == nil && query.Receipt.Reference.SessionId == nil {
					t.Fatalf("retained receipt unreadable: %s %s", retained.Status, retained.Data)
				}
				if len(f.provider.dispatched) != sends+1 {
					t.Fatal("effect count", len(f.provider.dispatched)-sends)
				}
			})
		}
	}
}
