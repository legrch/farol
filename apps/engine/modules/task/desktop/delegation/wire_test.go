package delegation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/contracts/thread"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
	desktopserver "github.com/legrch/farol/pkg/server"
)

func TestTaskWireFailureKeepsUncertaintyAndSanitizes(t *testing.T) {
	for _, tc := range []struct{ code, status string }{{"TASK_REQUEST_CANCELLED", "unknown"}, {"TASK_OUTCOME_UNKNOWN", "unknown"}, {"TASK_UNAVAILABLE", "unavailable"}, {"TASK_STATE_REFUSED", "refused"}, {"private\ntext", "unknown"}} {
		got, err := wireFailure(&Failure{tc.code})
		if err != nil || got.Status != tc.status {
			t.Fatal(got, err)
		}
		if tc.code == "private\ntext" && got.Code != "TASK_OUTCOME_UNKNOWN" {
			t.Fatal("raw diagnostic escaped")
		}
	}
	if _, err := wireFailure(errors.New("private diagnostic")); err == nil {
		t.Fatal("unclassified failure invented a receipt")
	}
	if ((*Ingress)(nil)).Methods() != nil {
		t.Fatal("nil Task advertised capabilities")
	}
}

func TestTaskWireFailureClassifiesEveryAdmittedCode(t *testing.T) {
	refused := []string{"TASK_INPUT_INVALID", "TASK_IDENTITY_MISMATCH", "TASK_NOT_FOUND", "TASK_OPERATION_CONFLICT", "TASK_PROJECT_BUSY", "TASK_STATE_REFUSED", "TASK_RUNTIME_INPUT_INVALID", "TASK_RUNTIME_IDENTITY_MISMATCH"}
	unavailable := []string{"TASK_UNAVAILABLE", "TASK_CAPABILITY_UNAVAILABLE", "TASK_RUNTIME_UNAVAILABLE", "TASK_RUNTIME_OWNER_UNAVAILABLE", "TASK_RUNTIME_AUTHORITY_UNAVAILABLE", "TASK_RUNTIME_CODEX_ADAPTER_UNAVAILABLE", "TASK_RUNTIME_CLAUDE_SELECTION_UNAVAILABLE", "TASK_RUNTIME_COMPUTER_PROCESS_UNAVAILABLE", "TASK_RUNTIME_CLAUDE_HOST_UNAVAILABLE", "TASK_RUNTIME_RESERVATION_UNAVAILABLE", "TASK_RUNTIME_PROVIDER_UNAVAILABLE", "TASK_RUNTIME_CAPABILITY_UNAVAILABLE"}
	unknown := []string{"TASK_OUTCOME_UNKNOWN", "TASK_REQUEST_CANCELLED", "TASK_OBSERVATION_UNKNOWN", "TASK_RUNTIME_OUTCOME_UNKNOWN", "TASK_RUNTIME_RESERVATION_UNKNOWN", "TASK_NEW_CODE_9", strings.Repeat("A", 128)}
	for status, codes := range map[string][]string{"refused": refused, "unavailable": unavailable, "unknown": unknown} {
		for _, code := range codes {
			got, err := wireFailure(&Failure{code})
			if err != nil || got.Status != status || got.Code != code || got.Data != nil {
				t.Fatal(code, status, got, err)
			}
		}
	}
	for _, code := range []string{"", strings.Repeat("A", 129), "task_unavailable", "TASK-UNAVAILABLE", "TASK UNAVAILABLE"} {
		got, err := wireFailure(&Failure{code})
		if err != nil || got.Status != "unknown" || got.Code != "TASK_OUTCOME_UNKNOWN" {
			t.Fatal(code, got, err)
		}
	}
	wrapped, err := wireFailure(fmt.Errorf("wrapped: %w", &Failure{"TASK_NOT_FOUND"}))
	if err != nil || wrapped.Status != "refused" || wrapped.Code != "TASK_NOT_FOUND" {
		t.Fatal(wrapped, err)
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
	methods := delegationTestNew(t, f.selected(t, 1)).Methods()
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
	next := delegationTestNew(t, f.selected(t, 2)).Methods()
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
	methods := delegationTestNew(t, f.selected(t, 1)).Methods()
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
	unavailable := delegationTestNew(t, Selected{Parent: f.parent}).Methods()
	if out := delegationTestCall(t, unavailable, "task.resolve", "", "{}"); out.Status != "unavailable" || out.Code != "TASK_UNAVAILABLE" {
		t.Fatal(out)
	}
}

func TestSelectedOutcomeKeepsUncertaintyAndSanitizes(t *testing.T) {
	for _, c := range []struct {
		err          error
		status, code string
	}{
		{task.ErrIdentity, "refused", "TASK_IDENTITY_MISMATCH"},
		{task.ErrState, "refused", "TASK_STATE_REFUSED"},
		{task.ErrInvalid, "refused", "TASK_INPUT_INVALID"},
		{task.ErrUnavailable, "unavailable", "TASK_UNAVAILABLE"},
		{task.ErrUnsupported, "unavailable", "TASK_UNAVAILABLE"},
		{context.Canceled, "unknown", "TASK_REQUEST_CANCELLED"},
		{context.DeadlineExceeded, "unknown", "TASK_REQUEST_CANCELLED"},
		{task.ErrUnknown, "unknown", "TASK_OBSERVATION_UNKNOWN"},
		{errors.New("other"), "unknown", "TASK_OBSERVATION_UNKNOWN"},
		{&thread.Failure{Code: "private provider detail"}, "unknown", "TASK_OBSERVATION_UNKNOWN"},
		{&thread.Failure{Code: "TASK_STATE_REFUSED"}, "refused", "TASK_STATE_REFUSED"},
	} {
		out, err := SelectedOutcome(c.err)
		if err != nil || out.Status != c.status || out.Code != c.code || len(out.Data) != 0 {
			t.Fatal("wire outcome crossed", c.err, out, err)
		}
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
				call := delegationTestFramed(t, ingress.Methods())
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
