package delegation

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	profilesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	admissionct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/admission"
	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	observationct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/observation"
)

func TestIngressPassesEachOperationItsSelectedValues(t *testing.T) {
	f := delegationTestSetup(t, task.Codex)
	ctx := context.Background()
	selected := f.selected(t, 1)
	g := delegationTestNew(t, selected)
	if g.scope != selected.Scope || g.Control() != selected.Control {
		t.Fatal("selection changed")
	}
	resolved, err := g.Resolve(ctx)
	if err != nil || resolved.Binding.Model != "model" {
		t.Fatal(resolved, err)
	}
	created, err := g.Create(ctx, "create", CreateRequest{Message: "first"})
	if err != nil || created.TaskID != "task" || created.Receipt.State != controlct.Known {
		t.Fatal(created, err)
	}
	if _, err = g.Message(ctx, "steer", MessageRequest{DispatchID: "create", Message: "adjust"}); err != nil {
		t.Fatal(err)
	}
	if out, err := g.Message(ctx, "crossed", MessageRequest{DispatchID: "other", Message: "adjust"}); err == nil || out != nil || len(f.provider.dispatched) != 2 {
		t.Fatal("steer reached another dispatch", out, err)
	}
	running, err := g.Status(ctx, DispatchRequest{DispatchID: "create"})
	if err != nil || running.Lifecycle != controlct.Running || running.Retained || running.Text != "" || running.TaskID != "task" || running.DispatchID != "create" {
		t.Fatal(running, err)
	}
	observed, err := g.Observe(ctx)
	if err != nil || observed.Lifecycle != controlct.Completed || observed.DispatchID != "create" {
		t.Fatal("terminal observation was not returned after it closed the admission", observed, err)
	}
	result, err := g.Result(ctx, DispatchRequest{DispatchID: "create"})
	if err != nil || !result.Retained || result.Text != "result 1" || result.Reference.TurnID != "turn-1" || result.Delivery != "not_observed" || result.ResultEvidence == "" {
		t.Fatal(result, err)
	}
	status, err := g.Status(ctx, DispatchRequest{DispatchID: "create"})
	if err != nil || status.Text != "" || !status.Retained {
		t.Fatal("status disclosed the result", status, err)
	}
	operation, err := g.Operation(ctx, OperationRequest{OperationID: "create"})
	if err != nil || operation.OperationID != "create" || operation.TaskID != "task" {
		t.Fatal(operation, err)
	}
	observation, err := g.Observation(ctx, ObservationRequest{DispatchID: "create"})
	if err != nil || observation.DispatchID != "create" || observation.Result != "" {
		t.Fatal("default page refused or result disclosed", observation, err)
	}
	_, err = g.Observation(ctx, ObservationRequest{DispatchID: "create", Limit: 33})
	delegationTestFailure(t, err, "TASK_INPUT_INVALID")

	next := delegationTestNew(t, f.selected(t, 2))
	if _, err = next.Continue(ctx, "follow", ContinueRequest{DispatchID: "create", Message: "second"}); err != nil {
		t.Fatal(err)
	}
	want := []struct {
		operation, message string
		action             task.Action
		epoch              uint64
	}{{"create", "first", task.Create, 1}, {"steer", "adjust", task.Message, 1}, {"follow", "second", task.Continue, 2}}
	if len(f.provider.dispatched) != len(want) {
		t.Fatal(f.provider.dispatched)
	}
	for n, d := range f.provider.dispatched {
		i := d.Intent
		if i.OperationID != want[n].operation || d.Message != want[n].message || i.Action != want[n].action || i.TaskID != "task" || i.Admission.TaskEpoch != want[n].epoch || i.Binding != f.provider.binding || i.Parent != (task.Parent{ThreadID: "parent", TurnID: "parent-turn"}) {
			t.Fatal("dispatch changed", n, d)
		}
	}
}

func TestIngressResumesOnlyTheNamedDispatch(t *testing.T) {
	f := delegationTestSetup(t, task.Claude)
	ctx := context.Background()
	g := delegationTestNew(t, f.selected(t, 1))
	if _, err := g.Create(ctx, "create", CreateRequest{Message: "first"}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Observe(ctx); err != nil {
		t.Fatal(err)
	}
	next := delegationTestNew(t, f.selected(t, 2))
	if out, err := next.Resume(ctx, "crossed", ResumeRequest{DispatchID: "other", Message: "second"}); err == nil || out != nil || len(f.provider.dispatched) != 1 {
		t.Fatal("resume reached another dispatch", out, err)
	}
	out, err := next.Resume(ctx, "resume", ResumeRequest{DispatchID: "create", Message: "second"})
	if err != nil || out.Receipt.State != controlct.Known || len(f.provider.dispatched) != 2 {
		t.Fatal(out, err)
	}
	if d := f.provider.dispatched[1]; d.Intent.Action != task.Resume || d.Intent.OperationID != "resume" || d.Message != "second" || d.Intent.Expected.InvocationID != "create" {
		t.Fatal("resume changed", d)
	}
}

func TestIngressRefusesAnswersForAnotherSelection(t *testing.T) {
	f := delegationTestSetup(t, task.Codex)
	ctx := context.Background()
	selected := f.selected(t, 1)
	g := delegationTestNew(t, selected)
	drifted := selected
	drifted.Binding.ConfigDigest = "another-digest"
	other := delegationTestNew(t, drifted)
	_, err := other.Resolve(ctx)
	delegationTestFailure(t, err, "TASK_IDENTITY_MISMATCH")
	if _, err = g.Create(ctx, "create", CreateRequest{Message: "first"}); err != nil {
		t.Fatal(err)
	}
	_, err = other.Observe(ctx)
	delegationTestFailure(t, err, "TASK_IDENTITY_MISMATCH")
	foreign := selected
	foreign.Scope.TaskID = "another-task"
	out, err := delegationTestNew(t, foreign).Operation(ctx, OperationRequest{OperationID: "create"})
	if out != nil {
		t.Fatal("another task's operation disclosed", out)
	}
	delegationTestFailure(t, err, "TASK_IDENTITY_MISMATCH")
}

func TestIngressWithoutContractsOrContextIsUnavailable(t *testing.T) {
	ctx := context.Background()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	var absent *Ingress
	bare := delegationTestNew(t, Selected{Parent: controlct.Parent{ThreadID: "parent", TurnID: "parent-turn"}})
	f := delegationTestSetup(t, task.Codex)
	composed := delegationTestNew(t, f.selected(t, 1))
	for _, sample := range []struct {
		ingress *Ingress
		ctx     context.Context
		code    string
	}{{absent, ctx, "TASK_UNAVAILABLE"}, {bare, ctx, "TASK_UNAVAILABLE"}, {composed, cancelled, "TASK_REQUEST_CANCELLED"}} {
		g, ctx := sample.ingress, sample.ctx
		for _, call := range []func() error{
			func() error { _, err := g.Resolve(ctx); return err },
			func() error { _, err := g.Create(ctx, "create", CreateRequest{}); return err },
			func() error { _, err := g.Continue(ctx, "continue", ContinueRequest{}); return err },
			func() error { _, err := g.Resume(ctx, "resume", ResumeRequest{}); return err },
			func() error { _, err := g.Message(ctx, "message", MessageRequest{}); return err },
			func() error { _, err := g.Observe(ctx); return err },
			func() error { _, err := g.Observation(ctx, ObservationRequest{}); return err },
			func() error { _, err := g.Status(ctx, DispatchRequest{}); return err },
			func() error { _, err := g.Result(ctx, DispatchRequest{}); return err },
			func() error { _, err := g.Operation(ctx, OperationRequest{}); return err },
		} {
			delegationTestFailure(t, call(), sample.code)
		}
	}
}

func TestNewIngressRefusesAnUnusableInitiatingTurn(t *testing.T) {
	for _, parent := range []controlct.Parent{{}, {ThreadID: "parent"}, {TurnID: "turn"}} {
		delegationTestComposed(t, CheckParent(parent), "TASK_INPUT_INVALID")
		g, err := NewIngress(Selected{Parent: parent})
		if g != nil {
			t.Fatal("unusable parent composed")
		}
		delegationTestComposed(t, err, "TASK_INPUT_INVALID")
	}
	if err := CheckParent(controlct.Parent{ThreadID: "parent", TurnID: "turn"}); err != nil {
		t.Fatal(err)
	}
}

func TestIngressBodiesCarryNoAuthority(t *testing.T) {
	for _, body := range []any{CreateRequest{}, ContinueRequest{}, ResumeRequest{}, MessageRequest{}, DispatchRequest{}, OperationRequest{}, ObservationRequest{}} {
		typeOf := reflect.TypeOf(body)
		for n := 0; n < typeOf.NumField(); n++ {
			name := typeOf.Field(n).Name
			for _, forbidden := range []string{"TaskID", "OwnerID", "SessionID", "TaskEpoch", "TurnID", "Provider", "Model", "Effort", "Selection", "Grant", "Parent"} {
				if name == forbidden {
					t.Fatal("body carries authority", typeOf, name)
				}
			}
		}
	}
}

func TestARefusalIsReadByItsCodeWhicheverItIs(t *testing.T) {
	served, composed := &Failure{Code: "TASK_NOT_FOUND"}, profilesvc.Refuse("TASK_RUNTIME_INPUT_INVALID")
	for name, sample := range map[string]struct {
		err  error
		code string
		ok   bool
	}{
		"served":           {served, "TASK_NOT_FOUND", true},
		"composed":         {composed, "TASK_RUNTIME_INPUT_INVALID", true},
		"wrapped served":   {fmt.Errorf("late: %w", served), "TASK_NOT_FOUND", true},
		"wrapped composed": {errors.Join(errors.New("closed"), composed), "TASK_RUNTIME_INPUT_INVALID", true},
		"another":          {errors.New("private diagnostic"), "", false},
		"none":             {nil, "", false},
	} {
		if code, ok := refusalCode(sample.err); code != sample.code || ok != sample.ok {
			t.Fatal(name, code, ok)
		}
	}
	if served.Error() != "TASK_NOT_FOUND" {
		t.Fatal(served.Error())
	}
	// A request answers its own refusal for one that composition made.
	delegationTestFailure(t, failure(composed), "TASK_RUNTIME_INPUT_INVALID")
	out, err := refusal(composed)
	if err != nil || out.Status != "refused" || out.Code != "TASK_RUNTIME_INPUT_INVALID" {
		t.Fatal(out, err)
	}
}

func TestTaskIngressErrorKeepsTheOwningBoundaryCode(t *testing.T) {
	control := &controlct.Failure{Code: "TASK_OPERATION_CONFLICT"}
	for _, sample := range []struct {
		err  error
		code string
	}{
		{context.Canceled, "TASK_REQUEST_CANCELLED"},
		{fmt.Errorf("late: %w", context.DeadlineExceeded), "TASK_REQUEST_CANCELLED"},
		{errors.Join(control, context.Canceled), "TASK_REQUEST_CANCELLED"},
		{fmt.Errorf("boundary: %w", control), "TASK_OPERATION_CONFLICT"},
		{&observationct.Failure{Code: "TASK_OBSERVATION_UNKNOWN"}, "TASK_OBSERVATION_UNKNOWN"},
		{&admissionct.Failure{Code: "TASK_IDENTITY_MISMATCH"}, "TASK_IDENTITY_MISMATCH"},
		{&Failure{Code: "TASK_RUNTIME_OWNER_UNAVAILABLE"}, "TASK_RUNTIME_OWNER_UNAVAILABLE"},
		{errors.New("private diagnostic"), "TASK_OUTCOME_UNKNOWN"},
	} {
		delegationTestFailure(t, failure(sample.err), sample.code)
	}
}
