package delegation

import (
	"reflect"
	"testing"

	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	observationct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/observation"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestTaskWireMappingCarriesEveryModuleValue(t *testing.T) {
	reference := controlct.Reference{SessionID: "s", ThreadID: "th", TurnID: "tu", InvocationID: "in"}
	observed := observationct.Reference{SessionID: "s", ThreadID: "th", TurnID: "tu", InvocationID: "in"}
	text := func(v string) *string { return &v }
	wantReference := wire.TaskReference{SessionId: text("s"), ThreadId: text("th"), TurnId: text("tu"), InvocationId: text("in")}
	binding := controlct.Binding{Provider: "codex", ProfileID: "profile", HostID: "host", ProjectID: "project", WorkspaceID: "workspace", Project: controlct.Root{Path: "/p", Device: "1", Inode: "2", GitCommonDirectory: "/p/.git"}, Writer: controlct.Root{Path: "/w", Device: "3", Inode: "4", GitCommonDirectory: "/w/.git"}, ModelAlias: "alias", Model: "model", Effort: "high", ConfigDigest: "digest"}
	wantBinding := wire.TaskBinding{Provider: "codex", ProfileId: "profile", HostId: "host", ProjectId: "project", WorkspaceId: "workspace", Project: wire.TaskRoot{Path: "/p", Device: "1", Inode: "2", GitCommonDirectory: "/p/.git"}, Writer: wire.TaskRoot{Path: "/w", Device: "3", Inode: "4", GitCommonDirectory: "/w/.git"}, ModelAlias: "alias", Model: "model", Effort: "high", ConfigDigest: "digest"}
	for n, capabilities := range []controlct.Capabilities{{Create: true}, {Continue: true}, {Resume: true}, {Message: true}, {Cancel: true}} {
		got := wireResolution(&controlct.ResolveResponse{Binding: binding, Capabilities: capabilities})
		want := wire.TaskResolution{Binding: wantBinding, Capabilities: wire.TaskCapabilities{Create: n == 0, Continue: n == 1, Resume: n == 2, Message: n == 3, Cancel: n == 4}}
		if !reflect.DeepEqual(got, want) {
			t.Fatal("resolution", got)
		}
	}
	receipt := controlct.Receipt{State: "known", Code: "CODE", Reference: reference, Lifecycle: "running", Result: "text", CancelRequested: true}
	wantReceipt := wire.TaskReceipt{State: "known", Code: "CODE", Reference: wantReference, Lifecycle: text("running"), Result: "text", CancelRequested: true}
	if got := wireReceipt(receipt); !reflect.DeepEqual(got, wantReceipt) {
		t.Fatal("receipt", got)
	}
	if got := wireReceipt(controlct.Receipt{}); !reflect.DeepEqual(got, wire.TaskReceipt{}) {
		t.Fatal("absent values became present", got)
	}
	status := wireStatus(&controlct.StatusResponse{TaskID: "task", Binding: binding, Parent: controlct.Parent{ThreadID: "parent", TurnID: "turn"}, Reference: reference, Lifecycle: "completed", DispatchID: "dispatch", PendingOperationID: "pending", DeliveryDispatchID: "delivery", CancelRequested: true})
	if !reflect.DeepEqual(status, wire.TaskStatus{TaskId: "task", Binding: wantBinding, ParentThreadId: "parent", ParentTurnId: "turn", Reference: wantReference, Lifecycle: "completed", DispatchId: text("dispatch"), PendingOperationId: text("pending"), DeliveryDispatchId: text("delivery"), CancelRequested: true}) {
		t.Fatal("status", status)
	}
	operation := wireOperation(&controlct.OperationResponse{OperationID: "op", TaskID: "task", Action: "create", Lineage: reference, Receipt: receipt})
	if !reflect.DeepEqual(operation, wire.TaskOperation{OperationId: "op", TaskId: "task", Action: "create", Lineage: wantReference, Receipt: wantReceipt}) {
		t.Fatal("operation", operation)
	}
	dispatch := wireDispatch(&DispatchResponse{TaskID: "task", DispatchID: "dispatch", Reference: reference, Lifecycle: "failed", Pending: true, Retained: true, Text: "text", ResultEvidence: "evidence", Delivery: "delivery"})
	if !reflect.DeepEqual(dispatch, wire.TaskDispatch{TaskId: "task", DispatchId: "dispatch", Reference: wantReference, Lifecycle: "failed", Pending: true, Retained: true, Text: "text", ResultEvidence: "evidence", Delivery: "delivery"}) {
		t.Fatal("dispatch", dispatch)
	}
	event := observationct.Event{RunID: "run", DispatchID: "dispatch", EventID: "event", StreamID: "stream", Generation: 1, SourceSequence: 2, Sequence: 3, TimestampMillis: 18446744073709551615, Kind: "kind", Source: "source", ReportedLifecycle: "running", Reference: observed, ItemID: "item", HasExitCode: true, ExitCode: -7, PlanSteps: 5, CompletedSteps: 4}
	wantEvent := wire.TaskEvent{RunId: "run", DispatchId: "dispatch", EventId: "event", StreamId: "stream", Generation: "1", SourceSequence: "2", Sequence: "3", TimestampMillis: "18446744073709551615", Kind: "kind", Source: "source", ReportedLifecycle: "running", Reference: wantReference, ItemId: text("item"), HasExitCode: true, ExitCode: -7, PlanSteps: 5, CompletedSteps: 4}
	for n := range 5 {
		response := &observationct.Response{TaskID: "task", DispatchID: "dispatch", Reference: observed, Events: []observationct.Event{event}, Next: observationct.Cursor{StreamID: "next", Generation: 8, Sequence: 9}, Gap: n == 0, More: n == 1, SourceGap: n == 2, Pending: n == 3, Retained: n == 4, Lifecycle: "completed", Result: "result", ResultEvidence: "evidence", Delivery: "delivery"}
		want := wire.TaskObservation{TaskId: "task", DispatchId: "dispatch", Reference: wantReference, Events: []wire.TaskEvent{wantEvent}, Next: wire.TaskCursor{StreamId: "next", Generation: "8", Sequence: "9"}, Gap: n == 0, More: n == 1, SourceGap: n == 2, Pending: n == 3, Retained: n == 4, Lifecycle: "completed", Result: "result", ResultEvidence: "evidence", Delivery: "delivery"}
		if got := wireObservation(response); !reflect.DeepEqual(got, want) {
			t.Fatal("observation", got)
		}
	}
	if got := wireObservation(&observationct.Response{}); got.Events == nil {
		t.Fatal("empty event page must stay an array")
	}
}

func TestTaskWireMutationSurfacesRetainedCertainty(t *testing.T) {
	for _, sample := range []struct{ state, status, code string }{{"known", "ok", ""}, {"outcome_unknown", "unknown", "PROVIDER_CODE"}, {"refused", "refused", "PROVIDER_CODE"}} {
		out, err := wireMutation(&controlct.MutationResponse{OperationID: "op", TaskID: "task", Receipt: controlct.Receipt{State: controlct.ReceiptState(sample.state), Code: "PROVIDER_CODE"}})
		if err != nil || out.Status != sample.status || out.Code != sample.code || wire.Validate("TaskMutation", out.Data) != nil {
			t.Fatal(sample.state, out, err)
		}
	}
	if out, err := wireMutation(&controlct.MutationResponse{}); err == nil || out != nil {
		t.Fatal("invalid response published", out, err)
	}
}
