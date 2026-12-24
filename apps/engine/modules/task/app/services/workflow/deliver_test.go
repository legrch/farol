//go:build darwin || linux

package workflow_test

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	tasksvc "github.com/legrch/farol/apps/engine/modules/task/app/services/task"
	app "github.com/legrch/farol/apps/engine/modules/task/app/services/workflow"
	task "github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
)

func TestCompositionLostDeliveryACKKeepsFenceAndNeverResends(t *testing.T) {
	f := newComposition(t, fixturePlan("a"))
	f.tick(1, capability.WorkflowAdmitNew)
	f.provider.settle("task-a", "create-a", task.Completed, "A")
	f.tick(1, capability.WorkflowReconnect)
	f.delivery.lostACK = true
	r, err := deliverOf(f.workflow, testContext, f.plan)
	if err != nil {
		t.Fatal(err)
	}
	if progress(t, r, "a").Delivery != capability.WorkflowDeliveryUnknown || !progress(t, r, "a").Accepted {
		t.Fatalf("child completion/delivery conflated: %+v", r)
	}
	f.reopen()
	for range 3 {
		r, err = deliverOf(f.workflow, testContext, f.plan)
		if err != nil {
			t.Fatal(err)
		}
		if progress(t, r, "a").Delivery != capability.WorkflowDeliveryUnknown {
			t.Fatalf("unknown parent ACK fabricated: %+v", r)
		}
	}
	if len(f.delivery.sends) != 1 || len(f.provider.dispatches) != 1 {
		t.Fatal("ambiguous delivery was retried")
	}
	snap, err := f.journal.Read(testContext, "task-a")
	if err != nil || snap.Pending != "deliver-a" {
		t.Fatalf("delivery fence: %+v %v", snap, err)
	}
}

func TestCompositionLostDeliveryFinishACKReadsRetainedAcknowledgement(t *testing.T) {
	f := newComposition(t, fixturePlan("a"))
	f.tick(1, capability.WorkflowAdmitNew)
	f.provider.settle("task-a", "create-a", task.Completed, "A")
	f.tick(1, capability.WorkflowReconnect)
	f.faults.finish = true
	r, err := deliverOf(f.workflow, testContext, f.plan)
	if err != nil {
		t.Fatal(err)
	}
	if progress(t, r, "a").Delivery != capability.WorkflowDeliveryAcknowledged {
		t.Fatalf("durable parent ACK not read: %+v", r)
	}
	f.reopen()
	if _, err := deliverOf(f.workflow, testContext, f.plan); err != nil {
		t.Fatal(err)
	}
	if len(f.delivery.sends) != 1 {
		t.Fatal("retained acknowledged delivery repeated")
	}
}

func TestCompositionAuditDuplicateKnownDeliveryACKSendsExactlyOnce(t *testing.T) {
	f := newComposition(t, fixturePlan("a"))
	f.tick(1, capability.WorkflowAdmitNew)
	f.provider.settle("task-a", "create-a", task.Completed, "A")
	f.tick(1, capability.WorkflowReconnect)
	first, err := deliverOf(f.workflow, testContext, f.plan)
	if err != nil {
		t.Fatal(err)
	}
	if progress(t, first, "a").Delivery != capability.WorkflowDeliveryAcknowledged {
		t.Fatalf("first ACK: %+v", first)
	}
	op, err := f.journal.Lookup(testContext, "deliver-a")
	if err != nil || op == nil || !op.Settled || op.Receipt.State != task.Known || op.Intent.Parent != (task.Parent{ThreadID: "parent", TurnID: "parent-turn"}) {
		t.Fatalf("durable ACK: %+v %v", op, err)
	}
	for reopen := range 2 {
		if reopen == 1 {
			f.reopen()
		}
		for range 2 {
			r, err := deliverOf(f.workflow, testContext, f.plan)
			if err != nil {
				t.Fatal(err)
			}
			if progress(t, r, "a").Delivery != capability.WorkflowDeliveryAcknowledged {
				t.Fatalf("duplicate projection: %+v", r)
			}
			// The actual Task operation replay also returns only retained evidence.
			ack, err := f.tasks.children["task-a"].service.Deliver(testContext, tasksvc.DeliverCommand{TaskID: "task-a", OperationID: "deliver-a"})
			if err != nil || ack.Receipt != op.Receipt {
				t.Fatalf("duplicate owner ACK: %+v %v", ack, err)
			}
		}
	}
	if len(f.delivery.sends) != 1 || len(f.provider.dispatches) != 1 {
		t.Fatalf("known receipt repeated effects: sends=%d dispatches=%d", len(f.delivery.sends), len(f.provider.dispatches))
	}
}

func TestDeliverOperationReturnsReportResultAndNoResultForInvalidPlan(t *testing.T) {
	f := newComposition(t, fixturePlan("a"))
	out, err := f.workflow.Deliver(testContext, app.DeliverCommand{Plan: f.plan})
	if err != nil || out == nil || out.Report.WorkflowID != f.plan.ID || len(out.Report.Steps) != 1 || out.Report.Steps[0].Delivery == capability.WorkflowDeliveryAcknowledged {
		t.Fatalf("Deliver result: %+v, %v", out, err)
	}
	if out, err := f.workflow.Deliver(testContext, app.DeliverCommand{}); out != nil || !errors.Is(err, wf.ErrWorkflowInvalid) {
		t.Fatalf("invalid plan: %+v, %v", out, err)
	}
}
