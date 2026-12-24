package workflow

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	workflowrt "github.com/legrch/farol/apps/engine/modules/task/infra/workflow"

	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
)

// These bounded boundary tests complement the real Task composition tests.
// They prove no native provider, persistence or runtime admission behavior.
type scripted struct {
	records             map[string]capability.WorkflowRecord
	missing             bool
	resolves            map[string]bool
	effects             []string
	observed            capability.WorkflowResult
	readErr, observeErr error
}

func (f *scripted) Read(_ context.Context, _, op string) (capability.WorkflowRecord, error) {
	if f.readErr != nil {
		return capability.WorkflowRecord{}, f.readErr
	}
	return f.records[op], nil
}
func (f *scripted) Resolve(_ context.Context, s capability.WorkflowSelection) (map[wf.Capability]bool, error) {
	return map[wf.Capability]bool{wf.CapabilityCreate: f.resolves[s.ProjectID]}, nil
}
func (f *scripted) Create(_ context.Context, r capability.WorkflowLaunch) (capability.WorkflowRecord, error) {
	f.effects = append(f.effects, r.OperationID)
	out := capability.WorkflowRecord{Found: true, TaskID: r.TaskID, OperationID: r.OperationID, Action: "create", State: capability.WorkflowKnown, Outcome: wf.Running, Reference: capability.WorkflowReference{ThreadID: r.TaskID, TurnID: r.OperationID}}
	f.records[r.OperationID] = out
	return out, nil
}
func (f *scripted) Observe(context.Context, string) (capability.WorkflowResult, error) {
	return f.observed, f.observeErr
}
func (f *scripted) Cancel(context.Context, capability.WorkflowTarget) (capability.WorkflowRecord, error) {
	panic("unexpected cancellation")
}
func (f *scripted) Deliver(context.Context, capability.WorkflowTarget) (capability.WorkflowRecord, error) {
	panic("unexpected delivery")
}
func (f *scripted) Followup(context.Context, capability.WorkflowFollowup) (capability.WorkflowRecord, error) {
	panic("unexpected followup")
}

// documents is the infrastructure's syntax check.
type documents = workflowrt.JSONOutputs

type inputs struct{}

func (inputs) Compose(_ context.Context, s wf.Step, _ map[string]string) (capability.WorkflowSelection, string, error) {
	return capability.WorkflowSelection{Provider: "codex", ProjectID: s.ID}, "synthetic input", nil
}

type guard struct{ deny, twice bool }

func (g guard) Do(_ context.Context, _ wf.Parent, _ string, call func() error) error {
	if g.deny {
		return wf.ErrWorkflowState
	}
	if err := call(); err != nil {
		return err
	}
	if g.twice {
		return call()
	}
	return nil
}
func smallPlan() wf.Plan {
	return wf.Plan{ID: "plan", Parent: wf.Parent{ThreadID: "parent", TurnID: "turn"}, Steps: []wf.Step{{ID: "a", TaskID: "task-a", OperationID: "create-a", CancelOperationID: "cancel-a", DeliveryOperationID: "deliver-a", Output: wf.Output{Kind: wf.OutputText, MaxBytes: 64}}, {ID: "b", TaskID: "task-b", OperationID: "create-b", CancelOperationID: "cancel-b", DeliveryOperationID: "deliver-b", Output: wf.Output{Kind: wf.OutputText, MaxBytes: 64}}}}
}
func budget(slots int) wf.Budget {
	return wf.Budget{Slots: slots, Available: map[wf.Capability]bool{wf.CapabilityCreate: true}}
}
func serviceFor(t *testing.T, f *scripted, g guard) *Service {
	t.Helper()
	s, err := New(f, inputs{}, g, documents{})
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func TestUnavailableSelectedProviderCannotStarveLaterIndependentStep(t *testing.T) {
	f := &scripted{records: map[string]capability.WorkflowRecord{}, resolves: map[string]bool{"b": true}}
	out, err := tickOf(serviceFor(t, f, guard{}), context.Background(), smallPlan(), budget(1), capability.WorkflowAdmitNew)
	if err != nil || !reflect.DeepEqual(f.effects, []string{"create-b"}) || out.Steps[0].State != wf.Unavailable || out.Steps[1].State != wf.Running {
		t.Fatalf("out=%+v effects=%v err=%v", out, f.effects, err)
	}
}
func TestObservationOnlyMissingChildAndZeroOrClosedBudgetNeverDispatch(t *testing.T) {
	for _, mode := range []capability.WorkflowMode{capability.WorkflowReconnect, capability.WorkflowAdmitNew} {
		for _, b := range []wf.Budget{budget(0), {Slots: 2, ParentClosed: true, Available: budget(2).Available}, {Slots: 2, Paused: true, Available: budget(2).Available}} {
			f := &scripted{records: map[string]capability.WorkflowRecord{}, resolves: map[string]bool{"a": true, "b": true}}
			out, err := tickOf(serviceFor(t, f, guard{}), context.Background(), smallPlan(), b, mode)
			if err != nil || len(f.effects) != 0 {
				t.Fatalf("out=%+v effects=%v err=%v", out, f.effects, err)
			}
			if mode == capability.WorkflowReconnect && out.Steps[0].State != wf.Unknown {
				t.Fatal("missing restored child became ready")
			}
		}
	}
}
func TestAdmissionRefusalOrRepeatedCallbackCannotProduceExtraEffects(t *testing.T) {
	for _, g := range []guard{{deny: true}, {twice: true}} {
		f := &scripted{records: map[string]capability.WorkflowRecord{}, resolves: map[string]bool{"a": true, "b": true}}
		out, err := tickOf(serviceFor(t, f, g), context.Background(), smallPlan(), budget(1), capability.WorkflowAdmitNew)
		if err != nil {
			t.Fatal(err)
		}
		if g.deny && len(f.effects) != 0 {
			t.Fatal("effect after refusal")
		}
		if g.twice && (len(f.effects) != 1 || out.Steps[0].State != wf.Unknown) {
			t.Fatalf("duplicate callback: %+v %v", out, f.effects)
		}
	}
}
func TestUncertainForeignAndMalformedRecordsDoNotDispatchOrFeedSuccessors(t *testing.T) {
	for _, r := range []capability.WorkflowRecord{
		{Found: true, TaskID: "task-a", OperationID: "create-a", Action: "create", State: capability.WorkflowUnknown},
		{Found: true, TaskID: "other", OperationID: "create-a", Action: "create", State: capability.WorkflowKnown, Outcome: wf.Completed, Output: "value", Reference: capability.WorkflowReference{ThreadID: "thread", TurnID: "turn"}},
		{Found: true, TaskID: "task-a", OperationID: "create-a", Action: "create", State: capability.WorkflowKnown, Outcome: wf.Completed, Output: "value"},
	} {
		f := &scripted{records: map[string]capability.WorkflowRecord{"create-a": r}, resolves: map[string]bool{"a": true, "b": true}}
		p := smallPlan()
		p.Steps[1].Dependencies = []string{"a"}
		out, err := tickOf(serviceFor(t, f, guard{}), context.Background(), p, budget(2), capability.WorkflowAdmitNew)
		if err != nil || len(f.effects) != 0 || out.Steps[0].State != wf.Unknown || out.Steps[0].Accepted {
			t.Fatalf("out=%+v effects=%v err=%v", out, f.effects, err)
		}
	}
}
func TestResultMustMatchExactDispatchAndRetainedOperation(t *testing.T) {
	r := capability.WorkflowRecord{Found: true, TaskID: "task-a", OperationID: "create-a", Action: "create", State: capability.WorkflowKnown, Outcome: wf.Running, Reference: capability.WorkflowReference{ThreadID: "thread", TurnID: "turn"}}
	for _, response := range []capability.WorkflowResult{
		{TaskID: "task-a", DispatchID: "old-epoch", Outcome: wf.Completed, Reference: r.Reference, Output: "value", Retained: true},
		{TaskID: "task-a", DispatchID: "create-a", Outcome: wf.Completed, Reference: capability.WorkflowReference{ThreadID: "thread", TurnID: "old-turn"}, Output: "value", Retained: true},
		{TaskID: "task-a", DispatchID: "create-a", Outcome: wf.Completed, Reference: r.Reference, Output: "value", Retained: true},
	} {
		f := &scripted{records: map[string]capability.WorkflowRecord{"create-a": r}, resolves: map[string]bool{"b": true}, observed: response}
		p := smallPlan()
		p.Steps[1].Dependencies = []string{"a"}
		out, err := tickOf(serviceFor(t, f, guard{}), context.Background(), p, budget(2), capability.WorkflowAdmitNew)
		if err != nil || len(f.effects) != 0 || out.Steps[0].State != wf.Unknown {
			t.Fatalf("wrong result accepted %+v %v", out, err)
		}
	}
}
func TestBoundaryReadFailuresRemainUnknownAndContextCancellationStopsEffects(t *testing.T) {
	f := &scripted{records: map[string]capability.WorkflowRecord{}, resolves: map[string]bool{"a": true, "b": true}, readErr: errors.New("private diagnostics")}
	out, err := tickOf(serviceFor(t, f, guard{}), context.Background(), smallPlan(), budget(12), capability.WorkflowAdmitNew)
	if err != nil || len(f.effects) != 0 || out.Steps[0].State != wf.Unknown || out.Steps[0].Delivery != capability.WorkflowDeliveryUnknown {
		t.Fatalf("read failure %+v %v", out, err)
	}
	c, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := tickOf(serviceFor(t, f, guard{}), c, smallPlan(), budget(12), capability.WorkflowAdmitNew); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func tickOf(s *Service, ctx context.Context, p wf.Plan, b wf.Budget, mode capability.WorkflowMode) (capability.WorkflowReport, error) {
	out, err := s.Tick(ctx, TickCommand{Plan: p, Budget: b, Mode: mode})
	if out == nil {
		return capability.WorkflowReport{}, err
	}
	return out.Report, err
}

type mutateAtRead struct {
	*scripted
	change func()
}

func (f *mutateAtRead) Read(ctx context.Context, taskID, op string) (capability.WorkflowRecord, error) {
	if f.change != nil {
		change := f.change
		f.change = nil
		change()
	}
	return f.scripted.Read(ctx, taskID, op)
}

type mutateComposer struct{}

func (mutateComposer) Compose(ctx context.Context, step wf.Step, deps map[string]string) (capability.WorkflowSelection, string, error) {
	if len(step.Required) != 0 {
		step.Required[0] = wf.CapabilityResume
	}
	return inputs{}.Compose(ctx, step, deps)
}

func TestCaptureCallerPlanAndBudgetBeforeFirstPortCall(t *testing.T) {
	p := smallPlan()
	b := budget(2)
	f := &scripted{records: map[string]capability.WorkflowRecord{}, resolves: map[string]bool{"a": true, "b": true}}
	ports := &mutateAtRead{scripted: f, change: func() {
		p.Steps[1].ID = "changed"
		p.Steps[1].OperationID = "changed-create"
		p.Steps[1].Dependencies = []string{"a"}
		b.Available[wf.CapabilityCreate] = false
	}}
	s, err := New(ports, inputs{}, guard{}, documents{})
	if err != nil {
		t.Fatal(err)
	}
	out, err := tickOf(s, context.Background(), p, b, capability.WorkflowAdmitNew)
	if err != nil || !reflect.DeepEqual(f.effects, []string{"create-a", "create-b"}) || out.Steps[1].StepID != "b" || out.Steps[1].OperationID != "create-b" {
		t.Fatalf("caller mutation crossed captured boundary: report=%+v effects=%v err=%v", out, f.effects, err)
	}
}

func TestComposerCannotMutateCapturedRequiredCapabilities(t *testing.T) {
	p := smallPlan()
	p.Steps[0].Required = []wf.Capability{wf.CapabilityCreate}
	f := &scripted{records: map[string]capability.WorkflowRecord{}, resolves: map[string]bool{"a": true, "b": true}}
	s, err := New(f, mutateComposer{}, guard{}, documents{})
	if err != nil {
		t.Fatal(err)
	}
	out, err := tickOf(s, context.Background(), p, budget(1), capability.WorkflowAdmitNew)
	if err != nil || !reflect.DeepEqual(f.effects, []string{"create-a"}) || p.Steps[0].Required[0] != wf.CapabilityCreate {
		t.Fatalf("composer mutation altered policy/caller: report=%+v effects=%v required=%v err=%v", out, f.effects, p.Steps[0].Required, err)
	}
}

func TestNewRefusesMissingPortsAndEngineKeepsTheOriginalRounds(t *testing.T) {
	f := &scripted{records: map[string]capability.WorkflowRecord{}, resolves: map[string]bool{"a": true, "b": true}}
	if _, err := New(nil, inputs{}, guard{}, documents{}); !errors.Is(err, wf.ErrWorkflowUnavailable) {
		t.Fatalf("nil tasks: %v", err)
	}
	if _, err := New(f, nil, guard{}, documents{}); !errors.Is(err, wf.ErrWorkflowUnavailable) {
		t.Fatalf("nil composer: %v", err)
	}
	if _, err := New(f, inputs{}, nil, documents{}); !errors.Is(err, wf.ErrWorkflowUnavailable) {
		t.Fatalf("nil admission: %v", err)
	}
	if _, err := New(f, inputs{}, guard{}, nil); !errors.Is(err, wf.ErrWorkflowUnavailable) {
		t.Fatal("accepted missing output syntax", err)
	}
	if engine, err := Engines(documents{})(nil, inputs{}, guard{}); engine != nil || !errors.Is(err, wf.ErrWorkflowUnavailable) {
		t.Fatalf("engine without tasks: %v, %v", engine, err)
	}
	engine, err := Engines(documents{})(f, inputs{}, guard{})
	if err != nil {
		t.Fatal(err)
	}
	report, err := engine.Tick(context.Background(), smallPlan(), budget(1), capability.WorkflowAdmitNew)
	if err != nil || report.WorkflowID != "plan" || len(report.Started) != 1 || len(f.effects) != 1 {
		t.Fatalf("engine tick: %+v, %v, effects=%v", report, err, f.effects)
	}
	if report, err = engine.Cancel(context.Background(), smallPlan()); err != nil || report.WorkflowID != "plan" || len(report.Steps) != 2 {
		t.Fatalf("engine cancel: %+v, %v", report, err)
	}
	if report, err = engine.Deliver(context.Background(), smallPlan()); err != nil || report.WorkflowID != "plan" || len(report.Steps) != 2 {
		t.Fatalf("engine deliver: %+v, %v", report, err)
	}
	// A refused plan yields the zero report with the original classified error.
	if report, err = engine.Tick(context.Background(), wf.Plan{}, budget(1), capability.WorkflowAdmitNew); !errors.Is(err, wf.ErrWorkflowInvalid) || report.WorkflowID != "" {
		t.Fatalf("engine invalid plan: %+v, %v", report, err)
	}
	// Cancellation after the round keeps the report beside the context error.
	c, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = engine.Tick(c, smallPlan(), budget(1), capability.WorkflowAdmitNew); !errors.Is(err, context.Canceled) {
		t.Fatalf("engine cancelled: %v", err)
	}
}

// A JSON step accepts exactly one well-formed document of bounded UTF-8 text.
// Its kind is read by nothing else, so a text step accepts the same bytes.
func TestCompletedJSONOutputIsAcceptedOnlyAsOneDocument(t *testing.T) {
	for _, tc := range []struct {
		output string
		want   wf.State
	}{
		{`{"a":1}`, wf.Completed}, {" [1,2] \n", wf.Completed}, {`"text"`, wf.Completed}, {`null`, wf.Completed},
		{``, wf.InvalidOutput}, {`{`, wf.InvalidOutput}, {`{} {}`, wf.InvalidOutput}, {`plain`, wf.InvalidOutput},
		{"\"\xff\"", wf.InvalidOutput},
	} {
		record := capability.WorkflowRecord{Found: true, TaskID: "task-a", OperationID: "create-a", Action: "create", State: capability.WorkflowKnown, Outcome: wf.Completed, Output: tc.output, Reference: capability.WorkflowReference{ThreadID: "thread", TurnID: "turn"}}
		f := &scripted{records: map[string]capability.WorkflowRecord{"create-a": record}, resolves: map[string]bool{}}
		p := smallPlan()
		p.Steps[0].Output.Kind = wf.OutputJSON
		out, err := tickOf(serviceFor(t, f, guard{}), context.Background(), p, budget(0), capability.WorkflowReconnect)
		if err != nil || out.Steps[0].State != tc.want || out.Steps[0].Accepted != (tc.want == wf.Completed) {
			t.Errorf("%q: %+v %v", tc.output, out.Steps[0], err)
		}
	}
}
