package workflow

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
)

// scriptedRoutes returns the configured route results without any Task owner.
type scriptedRoutes struct {
	resolved *control.ResolveResponse
	err      error
}

func (r scriptedRoutes) Original(context.Context, string, string) (*control.Contract, error) {
	return nil, r.err
}
func (r scriptedRoutes) Selected(context.Context, string) (*control.Contract, error) {
	return nil, r.err
}
func (r scriptedRoutes) Resolve(context.Context, capability.WorkflowSelection) (*control.ResolveResponse, error) {
	return r.resolved, r.err
}

func TestNewTasksRefusesMissingRoutes(t *testing.T) {
	if _, err := NewTasks(nil); !errors.Is(err, wf.ErrWorkflowUnavailable) {
		t.Fatalf("nil routes: %v", err)
	}
	if tasks, err := NewTasks(scriptedRoutes{}); err != nil || tasks == nil {
		t.Fatalf("routes accepted: %v %v", tasks, err)
	}
}

func TestLifecycleMapsEveryControlState(t *testing.T) {
	for in, want := range map[control.Lifecycle]wf.State{
		control.Running: wf.Running, control.Completed: wf.Completed, control.Failed: wf.Failed,
		control.Interrupted: wf.Cancelled, control.NeedsInput: wf.NeedsInput, control.Unknown: wf.Unknown, "other": wf.Unknown,
	} {
		if got := lifecycle(in); got != want {
			t.Fatalf("%s mapped to %s, want %s", in, got, want)
		}
	}
}

func TestRecordMapsReceiptAndRefusesMalformedIdentity(t *testing.T) {
	receipt := control.Receipt{State: control.Known, Lifecycle: control.Completed, Result: "out", CancelRequested: true, Reference: control.Reference{ThreadID: "thread", TurnID: "turn"}}
	got, err := record("task-a", "create-a", control.Create, receipt)
	want := capability.WorkflowRecord{Found: true, TaskID: "task-a", OperationID: "create-a", Action: "create", State: capability.WorkflowKnown, Outcome: wf.Completed, Reference: capability.WorkflowReference{ThreadID: "thread", TurnID: "turn"}, Output: "out", CancelRequested: true}
	if err != nil || got != want {
		t.Fatalf("record = %+v, %v", got, err)
	}
	for name, call := range map[string]func() (capability.WorkflowRecord, error){
		"task":   func() (capability.WorkflowRecord, error) { return record("", "create-a", control.Create, receipt) },
		"action": func() (capability.WorkflowRecord, error) { return record("task-a", "create-a", "bogus", receipt) },
		"receipt": func() (capability.WorkflowRecord, error) {
			return record("task-a", "create-a", control.Create, control.Receipt{State: "bogus"})
		},
	} {
		if out, err := call(); !errors.Is(err, wf.ErrWorkflowUnknown) || out != (capability.WorkflowRecord{}) {
			t.Fatalf("%s: %+v, %v", name, out, err)
		}
	}
}

func TestMutationKeepsFailuresAndRefusesForeignIdentity(t *testing.T) {
	boom := errors.New("boom")
	if _, err := mutation(nil, boom, "task-a", "op-a", control.Cancel); !errors.Is(err, boom) {
		t.Fatalf("error not preserved: %v", err)
	}
	for name, out := range map[string]*control.MutationResponse{
		"nil":       nil,
		"task":      {TaskID: "task-b", OperationID: "op-a"},
		"operation": {TaskID: "task-a", OperationID: "op-b"},
	} {
		if _, err := mutation(out, nil, "task-a", "op-a", control.Cancel); !errors.Is(err, wf.ErrWorkflowIdentity) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	ok := &control.MutationResponse{TaskID: "task-a", OperationID: "op-a", Receipt: control.Receipt{State: control.Rejected}}
	if got, err := mutation(ok, nil, "task-a", "op-a", control.Deliver); err != nil || got.State != capability.WorkflowRefused || got.Action != "deliver" {
		t.Fatalf("mutation = %+v, %v", got, err)
	}
}

func TestSelectionCarriesEveryField(t *testing.T) {
	got := selection(capability.WorkflowSelection{Provider: "codex", ProjectID: "p", WorkspaceID: "w", ModelAlias: "m", Effort: "high"})
	if got != (control.Selection{Provider: control.Codex, ProjectID: "p", WorkspaceID: "w", ModelAlias: "m", Effort: "high"}) {
		t.Fatalf("selection = %+v", got)
	}
}

func TestReadAndResolveRefuseBeforeAnyRouteIsUsed(t *testing.T) {
	ctx := context.Background()
	var missing *Tasks
	if _, err := missing.Read(ctx, "task-a", "op-a"); !errors.Is(err, wf.ErrWorkflowUnavailable) {
		t.Fatalf("nil Tasks read: %v", err)
	}
	tasks, _ := NewTasks(scriptedRoutes{err: errors.New("route must not be used")})
	if _, err := tasks.Read(ctx, "", "op-a"); !errors.Is(err, wf.ErrWorkflowInvalid) {
		t.Fatalf("invalid identity: %v", err)
	}
	if _, err := tasks.Resolve(ctx, capability.WorkflowSelection{Provider: "other"}); !errors.Is(err, wf.ErrWorkflowInvalid) {
		t.Fatalf("unsupported provider: %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := tasks.Read(cancelled, "task-a", "op-a"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled context: %v", err)
	}
}

func TestResolveRequiresMatchingBindingAndMapsCapabilities(t *testing.T) {
	in := capability.WorkflowSelection{Provider: "codex", ProjectID: "p", WorkspaceID: "w", ModelAlias: "m", Effort: "high"}
	binding := control.Binding{Provider: control.Codex, ProjectID: "p", WorkspaceID: "w", ModelAlias: "m", Effort: "high"}
	good := &control.ResolveResponse{Binding: binding, Capabilities: control.Capabilities{Create: true, Cancel: true}}
	tasks, _ := NewTasks(scriptedRoutes{resolved: good})
	caps, err := tasks.Resolve(context.Background(), in)
	if err != nil || !caps[wf.CapabilityCreate] || !caps[wf.CapabilityCancel] || caps[wf.CapabilityContinue] || caps[wf.CapabilityResume] || caps[wf.CapabilityMessage] {
		t.Fatalf("capabilities = %v, %v", caps, err)
	}
	foreign := *good
	foreign.Binding.WorkspaceID = "other"
	tasks, _ = NewTasks(scriptedRoutes{resolved: &foreign})
	if _, err := tasks.Resolve(context.Background(), in); !errors.Is(err, wf.ErrWorkflowIdentity) {
		t.Fatalf("foreign binding: %v", err)
	}
}
