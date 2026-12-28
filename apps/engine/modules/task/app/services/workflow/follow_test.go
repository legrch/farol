//go:build darwin || linux

package workflow_test

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	app "github.com/legrch/farol/apps/engine/modules/task/app/services/workflow"
	task "github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	workflowrt "github.com/legrch/farol/apps/engine/modules/task/infra/workflow"
)

func TestCompositionExplicitContinueUsesNewSelectedEpochAndRetainsOriginal(t *testing.T) {
	f := newComposition(t, fixturePlan("a"))
	f.tick(1, capability.WorkflowAdmitNew)
	request := capability.WorkflowFollowup{TaskID: "task-a", OperationID: "continue-a", ExpectedDispatchID: "create-a", Message: "explicit continuation"}
	if _, err := followOf(f.workflow, testContext, f.plan, "a", request); !errors.Is(err, wf.ErrWorkflowState) {
		t.Fatalf("running followup permitted: %v", err)
	}
	f.provider.settle("task-a", "create-a", task.Completed, "A")
	f.tick(1, capability.WorkflowReconnect)
	if _, err := followOf(f.workflow, testContext, f.plan, "a", request); !errors.Is(err, wf.ErrWorkflowState) {
		t.Fatalf("undelivered original followup permitted: %v", err)
	}
	if _, err := deliverOf(f.workflow, testContext, f.plan); err != nil {
		t.Fatal(err)
	}
	// A closed epoch cannot start another effect, even after a known completion.
	if _, err := followOf(f.workflow, testContext, f.plan, "a", request); !errors.Is(err, wf.ErrWorkflowUnknown) {
		t.Fatalf("old selected epoch: %v", err)
	}
	if len(f.provider.dispatches) != 1 {
		t.Fatal("old epoch dispatched followup")
	}
	f.selectFollowup("task-a", "continue-a", 2)
	r, err := followOf(f.workflow, testContext, f.plan, "a", request)
	if err != nil || r.State != capability.WorkflowKnown || r.Action != "continue" || r.OperationID != "continue-a" {
		t.Fatalf("explicit followup: %+v %v", r, err)
	}
	if len(f.provider.dispatches) != 2 || f.provider.dispatches[1].Intent.Expected != (task.Reference{ThreadID: "provider-task-a", TurnID: "create-a"}) || f.provider.dispatches[1].Intent.Admission.TaskEpoch != 2 {
		t.Fatalf("followup identity: %+v", f.provider.dispatches)
	}
	for _, message := range []string{request.Message, "changed message", request.Message} {
		request.Message = message
		prior, err := followOf(f.workflow, testContext, f.plan, "a", request)
		if !errors.Is(err, wf.ErrWorkflowState) || prior.OperationID != "continue-a" {
			t.Fatalf("existing effect attributed to new input: %+v %v", prior, err)
		}
		retained, err := readFollowupOf(f.workflow, testContext, f.plan, "a", "continue-a", false)
		if err != nil || retained != prior {
			t.Fatalf("original followup observation: %+v %v", retained, err)
		}
	}
	if len(f.provider.dispatches) != 2 {
		t.Fatal("followup operation replayed")
	}
	old, err := f.tasks.Read(testContext, "task-a", "create-a")
	if err != nil || old.Output != "A" || old.Outcome != wf.Completed {
		t.Fatalf("original result overwritten: %+v %v", old, err)
	}
}

func TestCompositionUnknownFollowupReadsOriginalAndNeverRepeatsEffect(t *testing.T) {
	f := newComposition(t, fixturePlan("a"))
	f.tick(1, capability.WorkflowAdmitNew)
	f.provider.settle("task-a", "create-a", task.Completed, "A")
	f.tick(1, capability.WorkflowReconnect)
	if _, err := deliverOf(f.workflow, testContext, f.plan); err != nil {
		t.Fatal(err)
	}
	f.selectFollowup("task-a", "continue-a", 2)
	f.provider.lostDispatchACK["task-a"] = true
	request := capability.WorkflowFollowup{TaskID: "task-a", OperationID: "continue-a", ExpectedDispatchID: "create-a", Message: "explicit continuation"}
	r, err := followOf(f.workflow, testContext, f.plan, "a", request)
	if err != nil || r.State != capability.WorkflowUnknown {
		t.Fatalf("unknown followup: %+v %v", r, err)
	}
	// Rebuild the workflow service; selected Task routes remain the original
	// trusted selection. Neither same nor changed content can resend its intent.
	f.workflow, err = app.New(f.tasks, f.composer, f.admission, workflowrt.JSONOutputs{})
	if err != nil {
		t.Fatal(err)
	}
	for _, message := range []string{request.Message, "changed message"} {
		request.Message = message
		prior, err := followOf(f.workflow, testContext, f.plan, "a", request)
		if !errors.Is(err, wf.ErrWorkflowState) || prior.State != capability.WorkflowUnknown {
			t.Fatalf("unknown effect repeated or changed: %+v %v", prior, err)
		}
		retained, err := readFollowupOf(f.workflow, testContext, f.plan, "a", "continue-a", false)
		if err != nil || retained.State != capability.WorkflowUnknown {
			t.Fatalf("unknown retained query: %+v %v", retained, err)
		}
	}
	if len(f.provider.dispatches) != 2 {
		t.Fatal("unknown followup redispatched")
	}
}

func TestCompositionOldDeliveryTargetRefusesCompletedExternalFollowup(t *testing.T) {
	f := newComposition(t, fixturePlan("a"))
	f.tick(1, capability.WorkflowAdmitNew)
	f.provider.settle("task-a", "create-a", task.Completed, "A")
	f.tick(1, capability.WorkflowReconnect)
	// A different authorized caller can change the Task outside this workflow.
	// It uses the actual same Owner with a new selected epoch, without delivering
	// the workflow's original result. This is why adapter exact guards are needed.
	f.selectFollowup("task-a", "external-followup", 2)
	request := capability.WorkflowFollowup{TaskID: "task-a", OperationID: "external-followup", ExpectedDispatchID: "create-a", Message: "external continuation"}
	if _, err := f.tasks.Followup(testContext, request); err != nil {
		t.Fatal(err)
	}
	f.provider.settle("task-a", "external-followup", task.Completed, "new result")
	if _, err := f.tasks.followupOperations["external-followup"].facade.Result(testContext, control.TaskRequest{TaskID: "task-a"}); err != nil {
		t.Fatal(err)
	}
	old, err := f.tasks.Read(testContext, "task-a", "create-a")
	if err != nil || old.Output != "A" {
		t.Fatalf("original result: %+v %v", old, err)
	}
	target := capability.WorkflowTarget{TaskID: "task-a", OperationID: "deliver-a", ExpectedDispatchID: "create-a", Reference: old.Reference}
	if _, err := f.tasks.Deliver(testContext, target); !errors.Is(err, wf.ErrWorkflowIdentity) {
		t.Fatalf("old target sent newer result: %v", err)
	}
	if _, err := deliverOf(f.workflow, testContext, f.plan); err != nil {
		t.Fatal(err)
	}
	if len(f.delivery.sends) != 0 {
		t.Fatal("new dispatch delivered under old workflow delivery identity")
	}
}

func TestCompositionFailedResultDeliveryAllowsExplicitSupportedFollowup(t *testing.T) {
	f := newComposition(t, fixturePlan("a"))
	f.tick(1, capability.WorkflowAdmitNew)
	f.provider.settle("task-a", "create-a", task.Failed, "")
	report := f.tick(1, capability.WorkflowReconnect)
	if progress(t, report, "a").Accepted {
		t.Fatal("failed output accepted for dependency")
	}
	delivered, err := deliverOf(f.workflow, testContext, f.plan)
	if err != nil || progress(t, delivered, "a").Delivery != capability.WorkflowDeliveryAcknowledged {
		t.Fatalf("failure delivery: %+v %v", delivered, err)
	}
	request := capability.WorkflowFollowup{TaskID: "task-a", OperationID: "continue-failed-a", ExpectedDispatchID: "create-a", Message: "synthetic recovery"}
	f.selectFollowup("task-a", request.OperationID, 2)
	r, err := followOf(f.workflow, testContext, f.plan, "a", request)
	if err != nil || r.State != capability.WorkflowKnown || r.Outcome != wf.Running || len(f.provider.dispatches) != 2 {
		t.Fatalf("known failed follow-up: %+v %v", r, err)
	}
}

func TestCompositionExplicitClaudeResumePreservesSessionAndNewInvocation(t *testing.T) {
	f := newCompositionFor(t, fixturePlan("a"), task.Claude)
	f.tick(1, capability.WorkflowAdmitNew)
	request := capability.WorkflowFollowup{TaskID: "task-a", OperationID: "resume-a", ExpectedDispatchID: "create-a", Message: "synthetic resume", Resume: true}
	if _, err := followOf(f.workflow, testContext, f.plan, "a", request); err == nil {
		t.Fatal("active Claude invocation resumed")
	}
	f.provider.settle("task-a", "create-a", task.Completed, "A")
	f.tick(1, capability.WorkflowReconnect)
	if _, err := deliverOf(f.workflow, testContext, f.plan); err != nil {
		t.Fatal(err)
	}
	f.selectFollowup("task-a", request.OperationID, 2)
	r, err := followOf(f.workflow, testContext, f.plan, "a", request)
	if err != nil || r.State != capability.WorkflowKnown || r.Reference.SessionID != "provider-task-a" || r.Reference.InvocationID != "resume-a" || r.Reference.ThreadID != "" || r.Reference.TurnID != "" {
		t.Fatalf("wrong resumed identity: %+v %v", r, err)
	}
	if len(f.provider.dispatches) != 2 || f.provider.dispatches[1].Intent.Action != task.Resume || f.provider.dispatches[1].Intent.Expected.InvocationID != "create-a" {
		t.Fatal("resume bypassed original Task control")
	}
	observed, err := readFollowupOf(f.workflow, testContext, f.plan, "a", request.OperationID, true)
	if err != nil || observed != r {
		t.Fatalf("resume observation: %+v %v", observed, err)
	}
}

func TestFollowOperationsReturnNoResultForInvalidPlanStepOrOperation(t *testing.T) {
	f := newComposition(t, fixturePlan("a"))
	request := capability.WorkflowFollowup{TaskID: "task-a", OperationID: "continue-a", ExpectedDispatchID: "create-a", Message: "again"}
	if out, err := f.workflow.Follow(testContext, app.FollowCommand{StepID: "a", Request: request}); out != nil || !errors.Is(err, wf.ErrWorkflowInvalid) {
		t.Fatalf("Follow invalid plan: %+v, %v", out, err)
	}
	if out, err := f.workflow.Follow(testContext, app.FollowCommand{Plan: f.plan, StepID: "missing", Request: request}); out != nil || !errors.Is(err, wf.ErrWorkflowInvalid) {
		t.Fatalf("Follow unknown step: %+v, %v", out, err)
	}
	if out, err := f.workflow.ReadFollowup(testContext, app.ReadFollowupQuery{StepID: "a", OperationID: "continue-a"}); out != nil || !errors.Is(err, wf.ErrWorkflowInvalid) {
		t.Fatalf("ReadFollowup invalid plan: %+v, %v", out, err)
	}
	if out, err := f.workflow.ReadFollowup(testContext, app.ReadFollowupQuery{Plan: f.plan, StepID: "a", OperationID: "create-a"}); out != nil || !errors.Is(err, wf.ErrWorkflowInvalid) {
		t.Fatalf("ReadFollowup colliding operation: %+v, %v", out, err)
	}
	out, err := f.workflow.ReadFollowup(testContext, app.ReadFollowupQuery{Plan: f.plan, StepID: "a", OperationID: "continue-a"})
	if err != nil || out == nil || out.Record.Found {
		t.Fatalf("ReadFollowup missing operation: %+v, %v", out, err)
	}
}
