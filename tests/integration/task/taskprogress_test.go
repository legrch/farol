package task_test

// Integration fixtures exercise real provider projection, Owner and Service.
// The existing memory backing models atomic publication only, not native storage.
import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/tests/support/taskfixture"
)

const taskProgressPrivate = "CONTROLLED_PRIVATE_TRANSCRIPT_SENTINEL"

func taskProgressNotice(method string, params map[string]any) []byte {
	raw, err := json.Marshal(map[string]any{"method": method, "params": params})
	if err != nil {
		panic(err)
	}
	return raw
}

func taskProgressScript(turn string) [][]byte {
	base := func() map[string]any { return map[string]any{"threadId": "thread-exact", "turnId": turn} }
	started := base()
	started["turn"] = map[string]any{"id": turn, "status": "inProgress"}
	tool := base()
	tool["item"] = map[string]any{"id": "tool-one", "type": "commandExecution", "command": taskProgressPrivate, "output": strings.Repeat(taskProgressPrivate, 2100)}
	plan := base()
	plan["plan"] = []any{map[string]any{"step": taskProgressPrivate, "status": "completed"}, map[string]any{"step": taskProgressPrivate, "status": "inProgress"}}
	claim := base()
	claim["item"] = map[string]any{"id": "claim-one", "type": "agentMessage", "text": taskProgressPrivate}
	terminal := base()
	terminal["turn"] = map[string]any{"id": turn, "status": "completed"}
	foreign := map[string]any{"threadId": "another-thread", "turn": map[string]any{"id": turn, "status": "completed"}}
	return [][]byte{taskProgressNotice("turn/completed", foreign), taskProgressNotice("turn/started", started), taskProgressNotice("item/started", tool), taskProgressNotice("turn/plan/updated", plan), taskProgressNotice("item/completed", claim), taskProgressNotice("turn/completed", terminal)}
}

func taskProgressEnable(f *taskfixture.TaskIngressTestFixture) {
	f.Pipe.Mu.Lock()
	defer f.Pipe.Mu.Unlock()
	f.Pipe.Notifications = func(req taskfixture.TaskIngressTestRPC) [][]byte {
		if req.Method != "turn/start" {
			return nil
		}
		return taskProgressScript(fmt.Sprintf("turn-%d", f.Pipe.Count("turn/start")))
	}
}

func TestTaskProgressBeforeTerminalThroughCommonWire(t *testing.T) {
	f := taskIngressTestSetup(t, false)
	taskProgressEnable(f)
	p := taskWireTestConnect(t, f.Ingress)
	taskfixture.TaskWireTestData[wire.TaskMutation](t, p.Call("task.create", "progress-1", `{"message":"controlled progress"}`), "TaskMutation")
	observed := taskfixture.TaskWireTestData[wire.TaskObservation](t, p.Call("task.observation.read", "", `{"dispatchId":"progress-1","includeResult":true}`), "TaskObservation")
	if observed.Lifecycle != "running" || observed.Retained || observed.Pending || observed.Result != "" || len(observed.Events) != 5 || observed.Gap || observed.SourceGap {
		t.Fatalf("progress was lost or promoted to completion: %+v", observed)
	}
	kinds := []string{"provider_started", "tool_started", "checkpoint_ready", "model_claim", "provider_terminal"}
	for n, e := range observed.Events {
		if e.Kind != kinds[n] || e.Sequence != fmt.Sprint(n+1) || e.DispatchId != "progress-1" || e.Reference.TurnId == nil || *e.Reference.TurnId != "turn-1" {
			t.Fatal("uncorrelated metadata", e)
		}
	}
	checkpoint := observed.Events[2]
	if checkpoint.Source != "advisory_model" || checkpoint.PlanSteps != 2 || checkpoint.CompletedSteps != 1 || observed.Events[3].Source != "advisory_model" || observed.Events[4].ReportedLifecycle != "completed" {
		t.Fatal("evidence classification", observed.Events)
	}
	if f.Pipe.Count("thread/read") != 0 {
		t.Fatal("retained progress polled provider")
	}
	raw, _ := json.Marshal(observed)
	if strings.Contains(string(raw), taskProgressPrivate) {
		t.Fatal("private provider body escaped projection")
	}
	cursor, _ := json.Marshal(wire.TaskObservationRequest{DispatchId: "progress-1", Cursor: &observed.Next})
	replay := taskfixture.TaskWireTestData[wire.TaskObservation](t, p.Call("task.observation.read", "", string(cursor)), "TaskObservation")
	if len(replay.Events) != 0 || replay.Gap || replay.Retained || replay.Next != observed.Next {
		t.Fatal("cursor replay advanced or settled", replay)
	}
	f.Pipe.Complete("turn-1")
	taskfixture.TaskWireTestData[wire.TaskStatus](t, p.Call("task.observe", "", "{}"), "TaskStatus")
	final := taskfixture.TaskWireTestData[wire.TaskObservation](t, p.Call("task.observation.read", "", `{"dispatchId":"progress-1","includeResult":true}`), "TaskObservation")
	if !final.Retained || final.Result != "retained turn-1" || final.Lifecycle != "completed" || final.Delivery != "not_observed" || !reflect.DeepEqual(final.Events, observed.Events) {
		t.Fatal("actual result or progress changed", final)
	}
	f.SelectTurn(t, 2)
	next := taskWireTestConnect(t, f.Ingress)
	taskfixture.TaskWireTestData[wire.TaskMutation](t, next.Call("task.continue", "progress-2", `{"dispatchId":"progress-1","message":"same task second turn"}`), "TaskMutation")
	second := taskfixture.TaskWireTestData[wire.TaskObservation](t, next.Call("task.observation.read", "", `{"dispatchId":"progress-2"}`), "TaskObservation")
	if len(second.Events) != 5 || second.Next.StreamId == observed.Next.StreamId || second.Reference.TurnId == nil || *second.Reference.TurnId != "turn-2" {
		t.Fatal("follow-up reused prior stream", second)
	}
	history := taskfixture.TaskWireTestData[wire.TaskObservation](t, next.Call("task.observation.read", "", `{"dispatchId":"progress-1","includeResult":true}`), "TaskObservation")
	if !reflect.DeepEqual(history, final) || f.Pipe.Count("thread/start") != 1 || f.Pipe.Count("turn/start") != 2 || f.Pipe.Launches.Load() != 1 {
		t.Fatal("history or exact session lost", history)
	}
	frames, _ := json.Marshal(append(p.Frames, next.Frames...))
	if strings.Contains(string(frames), taskProgressPrivate) {
		t.Fatal("private data reached common frame")
	}
	t.Logf("TASK_WIRE_CONTROLLED_FRAMES %s", frames)
}

func TestTaskProgressPublicationUnknownNeverRepeatsSend(t *testing.T) {
	f := taskIngressTestSetup(t, false)
	taskProgressEnable(f)
	f.Store.EventPublicationUnknown = true
	p := taskWireTestConnect(t, f.Ingress)
	result := p.Call("task.create", "event-unknown", `{"message":"event publication fault"}`)
	if result.Result == nil || result.Result.Status != "unknown" {
		t.Fatal("publication uncertainty lost", result)
	}
	retained := taskfixture.TaskWireTestData[wire.TaskOperation](t, p.Call("task.operation.status", "", `{"operationId":"event-unknown"}`), "TaskOperation")
	if retained.Receipt.State != "outcome_unknown" {
		t.Fatal("metadata became terminal receipt", retained)
	}
	for _, id := range []string{"event-unknown", "another-after-unknown"} {
		r := p.Call("task.create", id, `{"message":"event publication fault"}`)
		if r.Result == nil || r.Result.Status == "ok" {
			t.Fatal("uncertainty allowed dispatch", r)
		}
	}
	if f.Pipe.Count("turn/start") != 1 || f.Pipe.Count("thread/start") != 1 || f.Pipe.Launches.Load() != 1 {
		t.Fatal("publication failure caused another effect")
	}
}
