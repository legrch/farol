package delegation

import (
	"encoding/json"
	"reflect"
	"testing"

	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	observationct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/observation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// spelled reads message as the desktop does.
func spelled[T any](t *testing.T, message proto.Message) T {
	t.Helper()
	var out T
	raw, err := protojson.MarshalOptions{EmitDefaultValues: true}.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(string(raw), err)
	}
	return out
}

func TestTaskWireMappingCarriesEveryModuleValue(t *testing.T) {
	named := controlct.Reference{SessionID: "s", ThreadID: "th", TurnID: "tu", InvocationID: "in"}
	observed := observationct.Reference{SessionID: "s", ThreadID: "th", TurnID: "tu", InvocationID: "in"}
	text := func(v string) *string { return &v }
	wantReference := wire.TaskReference{SessionId: text("s"), ThreadId: text("th"), TurnId: text("tu"), InvocationId: text("in")}
	binding := controlct.Binding{Provider: "codex", ProfileID: "profile", HostID: "host", ProjectID: "project", WorkspaceID: "workspace", Project: controlct.Root{Path: "/p", Device: "1", Inode: "2", GitCommonDirectory: "/p/.git"}, Writer: controlct.Root{Path: "/w", Device: "3", Inode: "4", GitCommonDirectory: "/w/.git"}, ModelAlias: "alias", Model: "model", Effort: "high", ConfigDigest: "digest"}
	wantBinding := wire.TaskBinding{Provider: "codex", ProfileId: "profile", HostId: "host", ProjectId: "project", WorkspaceId: "workspace", Project: wire.TaskRoot{Path: "/p", Device: "1", Inode: "2", GitCommonDirectory: "/p/.git"}, Writer: wire.TaskRoot{Path: "/w", Device: "3", Inode: "4", GitCommonDirectory: "/w/.git"}, ModelAlias: "alias", Model: "model", Effort: "high", ConfigDigest: "digest"}
	for n, capabilities := range []controlct.Capabilities{{Create: true}, {Continue: true}, {Resume: true}, {Message: true}, {Cancel: true}} {
		got := spelled[wire.TaskResolution](t, resolution(&controlct.ResolveResponse{Binding: binding, Capabilities: capabilities}))
		want := wire.TaskResolution{Binding: wantBinding, Capabilities: wire.TaskCapabilities{Create: n == 0, Continue: n == 1, Resume: n == 2, Message: n == 3, Cancel: n == 4}}
		if !reflect.DeepEqual(got, want) {
			t.Fatal("resolution", got)
		}
	}
	kept := controlct.Receipt{State: "known", Code: "CODE", Reference: named, Lifecycle: "running", Result: "text", CancelRequested: true}
	wantReceipt := wire.TaskReceipt{State: "known", Code: "CODE", Reference: wantReference, Lifecycle: text("running"), Result: "text", CancelRequested: true}
	if got := spelled[wire.TaskReceipt](t, receipt(kept)); !reflect.DeepEqual(got, wantReceipt) {
		t.Fatal("receipt", got)
	}
	if got := spelled[wire.TaskReceipt](t, receipt(controlct.Receipt{})); !reflect.DeepEqual(got, wire.TaskReceipt{}) {
		t.Fatal("absent values became present", got)
	}
	told := spelled[wire.TaskStatus](t, status(&controlct.StatusResponse{TaskID: "task", Binding: binding, Parent: controlct.Parent{ThreadID: "parent", TurnID: "turn"}, Reference: named, Lifecycle: "completed", DispatchID: "dispatch", PendingOperationID: "pending", DeliveryDispatchID: "delivery", CancelRequested: true}))
	if !reflect.DeepEqual(told, wire.TaskStatus{TaskId: "task", Binding: wantBinding, ParentThreadId: "parent", ParentTurnId: "turn", Reference: wantReference, Lifecycle: "completed", DispatchId: text("dispatch"), PendingOperationId: text("pending"), DeliveryDispatchId: text("delivery"), CancelRequested: true}) {
		t.Fatal("status", told)
	}
	recalled := spelled[wire.TaskOperation](t, operation(&controlct.OperationResponse{OperationID: "op", TaskID: "task", Action: "create", Lineage: named, Receipt: kept}))
	if !reflect.DeepEqual(recalled, wire.TaskOperation{OperationId: "op", TaskId: "task", Action: "create", Lineage: wantReference, Receipt: wantReceipt}) {
		t.Fatal("operation", recalled)
	}
	dispatch := spelled[wire.TaskDispatch](t, dispatched(&DispatchResponse{TaskID: "task", DispatchID: "dispatch", Reference: named, Lifecycle: "failed", Pending: true, Retained: true, Text: "text", ResultEvidence: "evidence", Delivery: "delivery"}))
	if !reflect.DeepEqual(dispatch, wire.TaskDispatch{TaskId: "task", DispatchId: "dispatch", Reference: wantReference, Lifecycle: "failed", Pending: true, Retained: true, Text: "text", ResultEvidence: "evidence", Delivery: "delivery"}) {
		t.Fatal("dispatch", dispatch)
	}
	event := observationct.Event{RunID: "run", DispatchID: "dispatch", EventID: "event", StreamID: "stream", Generation: 1, SourceSequence: 2, Sequence: 3, TimestampMillis: 18446744073709551615, Kind: "tool_finished", Source: "provider_tool_receipt", ReportedLifecycle: "running", Reference: observed, ItemID: "item", HasExitCode: true, ExitCode: -7, PlanSteps: 5, CompletedSteps: 4}
	wantEvent := wire.TaskEvent{RunId: "run", DispatchId: "dispatch", EventId: "event", StreamId: "stream", Generation: "1", SourceSequence: "2", Sequence: "3", TimestampMillis: "18446744073709551615", Kind: "tool_finished", Source: "provider_tool_receipt", ReportedLifecycle: "running", Reference: wantReference, ItemId: text("item"), HasExitCode: true, ExitCode: -7, PlanSteps: 5, CompletedSteps: 4}
	for n := range 5 {
		response := &observationct.Response{TaskID: "task", DispatchID: "dispatch", Reference: observed, Events: []observationct.Event{event}, Next: observationct.Cursor{StreamID: "next", Generation: 8, Sequence: 9}, Gap: n == 0, More: n == 1, SourceGap: n == 2, Pending: n == 3, Retained: n == 4, Lifecycle: "completed", Result: "result", ResultEvidence: "evidence", Delivery: "delivery"}
		want := wire.TaskObservation{TaskId: "task", DispatchId: "dispatch", Reference: wantReference, Events: []wire.TaskEvent{wantEvent}, Next: wire.TaskCursor{StreamId: "next", Generation: "8", Sequence: "9"}, Gap: n == 0, More: n == 1, SourceGap: n == 2, Pending: n == 3, Retained: n == 4, Lifecycle: "completed", Result: "result", ResultEvidence: "evidence", Delivery: "delivery"}
		if got := spelled[wire.TaskObservation](t, observation(response)); !reflect.DeepEqual(got, want) {
			t.Fatal("observation", got)
		}
	}
	if got := spelled[wire.TaskObservation](t, observation(&observationct.Response{})); got.Events == nil {
		t.Fatal("empty event page must stay an array")
	}
}

func TestTaskWireMutationSurfacesRetainedCertainty(t *testing.T) {
	for _, sample := range []struct{ state, status, code string }{{"known", "", ""}, {"outcome_unknown", "unknown", "PROVIDER_CODE"}, {"refused", "refused", "PROVIDER_CODE"}} {
		out := mutation(&controlct.MutationResponse{OperationID: "op", TaskID: "task", Receipt: controlct.Receipt{State: controlct.ReceiptState(sample.state), Code: "PROVIDER_CODE"}})
		if status, code := certain(out); status != sample.status || code != sample.code || envelope.ValidateValue("TaskMutation", spelled[wire.TaskMutation](t, out)) != nil {
			t.Fatal(sample.state, status, code, out)
		}
	}
	if envelope.ValidateValue("TaskMutation", spelled[wire.TaskMutation](t, mutation(&controlct.MutationResponse{}))) == nil {
		t.Fatal("invalid response published")
	}
}

func TestAByteThatIsNoTextIsMarkedAsJSONMarksIt(t *testing.T) {
	raw := "a\xff\xfeb"
	encoded, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	var want string
	if err := json.Unmarshal(encoded, &want); err != nil {
		t.Fatal(err)
	}
	if got := receipt(controlct.Receipt{Result: raw}).GetResult(); got != want {
		t.Fatalf("%q, not %q", got, want)
	}
	if got := reference(controlct.Reference{ThreadID: raw}); got.GetThreadId() != want || got.TurnId != nil {
		t.Fatal(got)
	}
}
