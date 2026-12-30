package task_test

// CPU aggregate through the actual common framed Server and selected Task
// facade. Only native provider/storage/authority boundaries are scripted.
import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/bind"
	"github.com/legrch/farol/apps/engine/boot/container"
	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/delegation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/tests/support/taskfixture"
)

// taskWireTestTurn is the profile of one ingress that was already selected.
type taskWireTestTurn struct{ ingress *taskfixture.TaskIngress }

func (taskWireTestTurn) Available(context.Context) error { return nil }
func (p taskWireTestTurn) SelectCodex(context.Context, string) (*taskfixture.TaskIngress, error) {
	return p.ingress, nil
}

// taskWireTestConnect serves ingress alone, behind its handle; nil is a launch
// without selected turns.
func taskWireTestConnect(t *testing.T, ingress *taskfixture.TaskIngress) *taskfixture.TaskWireTestPeer {
	t.Helper()
	var surface *delegation.Surface[string]
	handle := &wire.TaskHandle{}
	if ingress != nil {
		var err error
		if surface, err = delegation.NewSurface[string](taskWireTestTurn{ingress}, map[string]*taskfixture.TaskIngress{}); err != nil {
			t.Fatal(err)
		}
		if handle, err = surface.SelectCodex(context.Background(), "turn"); err != nil {
			t.Fatal(err)
		}
	}
	methods, err := invocation.Open(bind.Delegation(surface))
	if err != nil {
		t.Fatal(err)
	}
	p := taskfixture.TaskWireTestConnectMethods(t, methods, wire.Context{ProfileId: "fixture-profile", BackendGeneration: "backend"})
	if id := handle.HandleId; id != "" {
		p.Rewrite = func(method, body string) string { return taskWireTestRouted(method, id, body) }
	}
	return p
}

// taskWireTestRouted is body as a request to the turn behind handle.
func taskWireTestRouted(method, handle, body string) string {
	switch method {
	case "task.resolve", "task.observe":
		return fmt.Sprintf(`{"handleId":%q}`, handle)
	case "task.create", "task.continue", "task.resume", "task.message":
		return fmt.Sprintf(`{"handleId":%q,"deadlineMillis":"%d","request":%s}`, handle, time.Now().Add(29*time.Second).UnixMilli(), body)
	}
	return fmt.Sprintf(`{"handleId":%q,"request":%s}`, handle, body)
}

func TestTaskWireConcreteJourneyAndRetainedFollowup(t *testing.T) {
	f := taskIngressTestSetup(t, false)
	p := taskWireTestConnect(t, f.Ingress)
	resolved := taskfixture.TaskWireTestData[wire.TaskResolution](t, p.Call("task.resolve", "", "{}"), "TaskResolution")
	if !resolved.Capabilities.Create || !resolved.Capabilities.Continue || resolved.Capabilities.Cancel || resolved.Binding.Model != "fixture-model" {
		t.Fatal(resolved)
	}
	created := taskfixture.TaskWireTestData[wire.TaskMutation](t, p.Call("task.create", "create-1", `{"message":"framed source task"}`), "TaskMutation")
	if created.OperationId != "create-1" || created.Receipt.Reference.ThreadId == nil || created.Receipt.Reference.TurnId == nil {
		t.Fatal(created)
	}
	reads := f.Pipe.Count("thread/read")
	running := taskfixture.TaskWireTestData[wire.TaskDispatch](t, p.Call("task.status", "", `{"dispatchId":"create-1"}`), "TaskDispatch")
	if running.Lifecycle != "running" || running.Retained || f.Pipe.Count("thread/read") != reads {
		t.Fatal(running)
	}
	f.Pipe.Complete("turn-1")
	observed := taskfixture.TaskWireTestData[wire.TaskStatus](t, p.Call("task.observe", "", "{}"), "TaskStatus")
	if observed.Lifecycle != "completed" || observed.DispatchId == nil || *observed.DispatchId != "create-1" {
		t.Fatal(observed)
	}
	first := taskfixture.TaskWireTestData[wire.TaskDispatch](t, p.Call("task.result", "", `{"dispatchId":"create-1"}`), "TaskDispatch")
	if !first.Retained || first.Text != "retained turn-1" || first.ResultEvidence != "task_journal" || first.Delivery != "not_observed" {
		t.Fatal(first)
	}
	metadata := taskfixture.TaskWireTestData[wire.TaskObservation](t, p.Call("task.observation.read", "", `{"dispatchId":"create-1","limit":1,"includeResult":false}`), "TaskObservation")
	if metadata.Result != "" || metadata.Next.Generation == "" || metadata.Next.Sequence == "" {
		t.Fatal(metadata)
	}
	f.SelectTurn(t, 2) // Trusted Root chooses a fresh facade; a body cannot do this.
	next := taskWireTestConnect(t, f.Ingress)
	stale := p.Call("task.continue", "stale-2", `{"dispatchId":"create-1","message":"old caller"}`)
	if stale.Result == nil || stale.Result.Status == "ok" || f.Pipe.Count("turn/start") != 1 {
		t.Fatal("stale selected facade dispatched", stale)
	}
	follow := taskfixture.TaskWireTestData[wire.TaskMutation](t, next.Call("task.continue", "follow-2", `{"dispatchId":"create-1","message":"same thread follow-up"}`), "TaskMutation")
	if !reflect.DeepEqual(follow.Receipt.Reference.ThreadId, created.Receipt.Reference.ThreadId) || follow.Receipt.Reference.TurnId == nil || *follow.Receipt.Reference.TurnId != "turn-2" {
		t.Fatal(follow)
	}
	reads = f.Pipe.Count("thread/read")
	historical := taskfixture.TaskWireTestData[wire.TaskDispatch](t, next.Call("task.result", "", `{"dispatchId":"create-1"}`), "TaskDispatch")
	if !reflect.DeepEqual(first, historical) || f.Pipe.Count("thread/read") != reads {
		t.Fatal("historical result substituted/polled", historical)
	}
	f.Pipe.Complete("turn-2")
	taskfixture.TaskWireTestData[wire.TaskStatus](t, next.Call("task.observe", "", "{}"), "TaskStatus")
	second := taskfixture.TaskWireTestData[wire.TaskDispatch](t, next.Call("task.result", "", `{"dispatchId":"follow-2"}`), "TaskDispatch")
	if second.Text != "retained turn-2" || second.Reference.TurnId == nil || *second.Reference.TurnId != "turn-2" || f.Pipe.Count("thread/start") != 1 || f.Pipe.Count("turn/start") != 2 || f.Pipe.Launches.Load() != 1 {
		t.Fatal(second)
	}
	// Verbose CPU evidence can be checked with the generated TypeScript validator.
	frames, err := json.Marshal(append(p.Frames, next.Frames...))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("TASK_WIRE_CONTROLLED_FRAMES %s", frames)
}

func TestTaskWireLostACKNeverBecomesSecondSend(t *testing.T) {
	f := taskIngressTestSetup(t, true)
	p := taskWireTestConnect(t, f.Ingress)
	taskfixture.TaskWireTestData[wire.TaskResolution](t, p.Call("task.resolve", "", "{}"), "TaskResolution")
	unknown := p.Call("task.create", "lost-create", `{"message":"one controlled effect"}`)
	if unknown.Result == nil || unknown.Result.Status != "unknown" || wire.Validate("TaskMutation", unknown.Result.Data) != nil {
		t.Fatalf("possible effect certainty lost: %+v", unknown)
	}
	before := f.Pipe.Count("turn/start")
	retained := taskfixture.TaskWireTestData[wire.TaskOperation](t, p.Call("task.operation.status", "", `{"operationId":"lost-create"}`), "TaskOperation")
	if retained.OperationId != "lost-create" || retained.Receipt.State != "outcome_unknown" {
		t.Fatal(retained)
	}
	for _, id := range []string{"lost-create", "changed-operation"} {
		result := p.Call("task.create", id, `{"message":"one controlled effect"}`)
		if result.Result == nil || result.Result.Status == "ok" {
			t.Fatal("unknown mutation redispatched", result)
		}
	}
	if before != 1 || f.Pipe.Count("turn/start") != before || f.Pipe.Count("thread/start") != 1 || f.Pipe.Launches.Load() != 1 {
		t.Fatal("extra effect or connection")
	}
}

func TestTaskWireRejectsCrossedContextAndBodyAuthorityBeforeProvider(t *testing.T) {
	f := taskIngressTestSetup(t, false)
	p := taskWireTestConnect(t, f.Ingress)
	for _, body := range []string{`{"message":"x","ownerId":"other"}`, `{"message":"x","model":"other"}`, `{"message":"x","taskEpoch":"99"}`, `{"message":"x","grant":{}}`, `{"message":"x","message":"y"}`} {
		r := p.Call("task.create", "reject", body)
		if r.Error == nil && (r.Result == nil || r.Result.Status != "refused") {
			t.Fatal("invalid body accepted", body, r)
		}
	}
	if r := p.Call("task.create", "", `{"message":"x"}`); r.Error == nil {
		t.Fatal("missing effect operation accepted")
	}
	p.Scope.BackendGeneration = "other-backend"
	if r := p.Call("task.create", "crossed", `{"message":"x"}`); r.Error == nil {
		t.Fatal("crossed backend accepted")
	}
	if f.Pipe.Launches.Load() != 0 || f.Pipe.Count("turn/start") != 0 {
		t.Fatal("rejected request reached provider")
	}
}

func TestTaskWireReadDoesNotLeakResultOrWidenPage(t *testing.T) {
	f := taskIngressTestSetup(t, false)
	p := taskWireTestConnect(t, f.Ingress)
	taskfixture.TaskWireTestData[wire.TaskMutation](t, p.Call("task.create", "create", `{"message":"read surface"}`), "TaskMutation")
	f.Pipe.Complete("turn-1")
	taskfixture.TaskWireTestData[wire.TaskStatus](t, p.Call("task.observe", "", "{}"), "TaskStatus")
	status := taskfixture.TaskWireTestData[wire.TaskDispatch](t, p.Call("task.status", "", `{"dispatchId":"create"}`), "TaskDispatch")
	if status.Text != "" || !status.Retained {
		t.Fatal(status)
	}
	reads := f.Pipe.Count("thread/read")
	for _, body := range []string{`{"dispatchId":"create","limit":33}`, `{"dispatchId":"create","cursor":{"streamId":"","generation":1,"sequence":"0"}}`, `{"dispatchId":"create","cursor":{"streamId":"","generation":"18446744073709551616","sequence":"0"}}`} {
		r := p.Call("task.observation.read", "", body)
		if r.Result == nil || r.Result.Status != "refused" {
			t.Fatal(body, r)
		}
	}
	if f.Pipe.Count("thread/read") != reads {
		t.Fatal("retained metadata queried provider")
	}
}

func TestTaskWireUnselectedRouteDoesNotAdvertiseCapability(t *testing.T) {
	p := taskWireTestConnect(t, nil)
	r := p.Call("task.create", "absent", `{"message":"no selected owner"}`)
	if r.Result == nil || r.Result.Status != "unavailable" || r.Result.Code == nil || *r.Result.Code != "capability_unavailable" {
		t.Fatal(r)
	}
}

func TestTaskIngressConstructorRefusesTheParentBeforeComposingARuntime(t *testing.T) {
	for _, parent := range []controlct.Parent{{}, {ThreadID: "parent"}, {TurnID: "turn"}} {
		_, err := container.NewTaskIngress(taskfixture.TaskRuntimeInputs{}, parent)
		taskRuntimeTestFailure(t, err, "TASK_INPUT_INVALID")
	}
}
