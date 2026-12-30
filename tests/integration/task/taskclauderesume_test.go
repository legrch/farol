package task_test

// Same source-only aggregate as taskclaude_test.go. Fresh Root invocation and
// higher Task admission are explicit; provider session and retained history stay
// exact. The controlled child is not an installed CLI or native qualification.
import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/tests/support/taskfixture"
)

func taskClaudeCompletedFirst(t *testing.T) (*taskClaudeFixture, *taskfixture.TaskWireTestPeer, wire.TaskDispatch) {
	t.Helper()
	f := taskClaudeSetup(t)
	p := taskWireTestConnect(t, f.ingress)
	taskfixture.TaskWireTestData[wire.TaskMutation](t, p.Call("task.create", "create-1", `{"message":"initial"}`), "TaskMutation")
	taskfixture.TaskWireTestData[wire.TaskStatus](t, p.Call("task.observe", "", "{}"), "TaskStatus")
	result := taskfixture.TaskWireTestData[wire.TaskDispatch](t, p.Call("task.result", "", `{"dispatchId":"create-1"}`), "TaskDispatch")
	if !result.Retained || result.Lifecycle != "completed" {
		t.Fatal("setup not settled", result)
	}
	return f, p, result
}

func TestTaskClaudeResumeCommonWireUsesExactSessionAndFreshInvocation(t *testing.T) {
	f, first, result := taskClaudeCompletedFirst(t)
	old := f.native
	f.clock.now = f.clock.now.Add(time.Hour)
	f.task.selectRoute(2)
	f.selectInvocation("resume-2", true)
	next := taskWireTestConnect(t, f.ingress)
	// Old facade cannot select a new operation, and no body can select latest.
	stale := first.Call("task.resume", "resume-2", `{"dispatchId":"create-1","message":"followup"}`)
	if stale.Result == nil || stale.Result.Status == "ok" || f.native.starts != 0 {
		t.Fatal("stale route admitted", stale)
	}
	wrong := next.Call("task.resume", "resume-2", `{"dispatchId":"not-current","message":"followup"}`)
	if wrong.Result == nil || wrong.Result.Status != "refused" || f.native.starts != 0 {
		t.Fatal("historical parent substituted", wrong)
	}
	started := taskfixture.TaskWireTestData[wire.TaskMutation](t, next.Call("task.resume", "resume-2", `{"dispatchId":"create-1","message":"followup"}`), "TaskMutation")
	if started.Receipt.Reference.SessionId == nil || *started.Receipt.Reference.SessionId != taskClaudeSession || started.Receipt.Reference.InvocationId == nil || *started.Receipt.Reference.InvocationId != "resume-2" {
		t.Fatal("resume selected a new session or old invocation", started)
	}
	progress := taskfixture.TaskWireTestData[wire.TaskObservation](t, next.Call("task.observation.read", "", `{"dispatchId":"resume-2","includeResult":true}`), "TaskObservation")
	if progress.Retained || progress.Lifecycle != "running" || len(progress.Events) != 1 || len(f.outputs) != 2 || f.native.reads != 1 {
		t.Fatal("missing useful progress before final", progress)
	}
	history := taskfixture.TaskWireTestData[wire.TaskDispatch](t, next.Call("task.result", "", `{"dispatchId":"create-1"}`), "TaskDispatch")
	if !reflect.DeepEqual(history, result) || old.reads != 2 || old.starts != 1 {
		t.Fatal("prior result changed or re-observed", history)
	}
	taskfixture.TaskWireTestData[wire.TaskStatus](t, next.Call("task.observe", "", "{}"), "TaskStatus")
	final := taskfixture.TaskWireTestData[wire.TaskDispatch](t, next.Call("task.result", "", `{"dispatchId":"resume-2"}`), "TaskDispatch")
	if !final.Retained || final.Text != "Retained resumed result" || final.Delivery != "not_observed" || f.native.starts != 1 || f.native.prepares != 1 || f.native.reservations != 1 || !f.native.deadline.After(old.deadline) {
		t.Fatal("resume did not settle exact invocation", final)
	}
	frames, _ := json.Marshal(append(first.Frames, next.Frames...))
	t.Logf("TASK_WIRE_CONTROLLED_FRAMES %s", frames)
}

func TestTaskClaudeResumeCommonWireLostStartACKNeverRetries(t *testing.T) {
	f, _, first := taskClaudeCompletedFirst(t)
	old := f.native
	f.task.selectRoute(2)
	f.selectInvocation("resume-2", true)
	f.native.unknownStart = true
	p := taskWireTestConnect(t, f.ingress)
	for _, id := range []string{"resume-2", "resume-2", "replacement-3"} {
		r := p.Call("task.resume", id, `{"dispatchId":"create-1","message":"followup"}`)
		if r.Result == nil || r.Result.Status == "ok" {
			t.Fatal("unknown resumed again", r)
		}
	}
	if f.native.starts != 1 || f.native.prepares != 1 || f.native.reservations != 1 || f.native.reads != 0 || old.starts != 1 || old.reads != 2 {
		t.Fatal("lost ACK caused another process")
	}
	history := taskfixture.TaskWireTestData[wire.TaskDispatch](t, p.Call("task.result", "", `{"dispatchId":"create-1"}`), "TaskDispatch")
	if !reflect.DeepEqual(history, first) {
		t.Fatal("unknown resume destroyed prior result", history)
	}
}
