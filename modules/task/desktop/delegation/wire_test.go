package delegation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/task/contracts/selectedthread"
	"github.com/legrch/farol/modules/task/domain/task"
	"github.com/legrch/farol/transport/desktop"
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
	refused := []string{"TASK_INPUT_INVALID", "TASK_IDENTITY_MISMATCH", "TASK_NOT_FOUND", "TASK_OPERATION_CONFLICT", "TASK_STATE_REFUSED", "TASK_RUNTIME_INPUT_INVALID", "TASK_RUNTIME_IDENTITY_MISMATCH"}
	unavailable := []string{"TASK_UNAVAILABLE", "TASK_CAPABILITY_UNAVAILABLE", "TASK_RUNTIME_UNAVAILABLE", "TASK_RUNTIME_OWNER_UNAVAILABLE", "TASK_RUNTIME_AUTHORITY_UNAVAILABLE", "TASK_RUNTIME_CODEX_ADAPTER_UNAVAILABLE", "TASK_RUNTIME_CLAUDE_SELECTION_UNAVAILABLE", "TASK_RUNTIME_COMPUTER_PROCESS_UNAVAILABLE", "TASK_RUNTIME_CLAUDE_HOST_UNAVAILABLE", "TASK_RUNTIME_PROVIDER_UNAVAILABLE", "TASK_RUNTIME_CAPABILITY_UNAVAILABLE"}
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

func delegationTestCall(t *testing.T, methods map[string]desktop.Method, name, operation, body string) *desktop.Outcome {
	t.Helper()
	out, err := methods[name].Handle(context.Background(), desktop.Request{RequestID: "request", OperationID: operation, Body: json.RawMessage(body)})
	if err != nil || out == nil {
		t.Fatal(name, out, err)
	}
	return out
}

func delegationTestData(t *testing.T, out *desktop.Outcome, shape string, value any) {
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
		{&selectedthread.Failure{Code: "private provider detail"}, "unknown", "TASK_OBSERVATION_UNKNOWN"},
		{&selectedthread.Failure{Code: "TASK_STATE_REFUSED"}, "refused", "TASK_STATE_REFUSED"},
	} {
		out, err := SelectedOutcome(c.err)
		if err != nil || out.Status != c.status || out.Code != c.code || len(out.Data) != 0 {
			t.Fatal("wire outcome crossed", c.err, out, err)
		}
	}
}
