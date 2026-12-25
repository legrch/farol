//go:build darwin || linux

package workflow_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	app "github.com/legrch/farol/apps/engine/modules/task/app/services/workflow"
	task "github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
)

func TestCompositionCancellationACKIsNotTerminalAndNotResent(t *testing.T) {
	f := newComposition(t, fixturePlan("a"))
	f.tick(1, capability.WorkflowAdmitNew)
	r, err := cancelOf(f.workflow, testContext, f.plan)
	if err != nil {
		t.Fatal(err)
	}
	if row := progress(t, r, "a"); row.State != wf.Running || !row.CancelRequested || row.Accepted {
		t.Fatalf("cancel acknowledged completion: %+v", row)
	}
	if len(f.provider.dispatches) != 2 || f.provider.dispatches[1].Intent.Action != task.Cancel {
		t.Fatalf("cancel dispatch: %+v", f.provider.dispatches)
	}
	f.reopen()
	if _, err := cancelOf(f.workflow, testContext, f.plan); err != nil {
		t.Fatal(err)
	}
	if len(f.provider.dispatches) != 2 {
		t.Fatal("cancel request repeated")
	}
	f.provider.settle("task-a", "create-a", task.Interrupted, "")
	if row := progress(t, f.tick(1, capability.WorkflowReconnect), "a"); row.State != wf.Cancelled || !row.CancelRequested || row.Accepted {
		t.Fatalf("terminal cancel: %+v", row)
	}
}

func TestCompositionAuditStaleCancellationCannotAffectActiveFollowup(t *testing.T) {
	f := newComposition(t, fixturePlan("a"))
	f.tick(1, capability.WorkflowAdmitNew)
	if _, err := cancelOf(f.workflow, testContext, f.plan); err != nil {
		t.Fatal(err)
	}
	f.provider.settle("task-a", "create-a", task.Interrupted, "")
	if row := progress(t, f.tick(1, capability.WorkflowReconnect), "a"); row.State != wf.Cancelled || !row.CancelRequested {
		t.Fatalf("original cancellation: %+v", row)
	}
	// Explicit workflow delivery delegates this terminal interruption to the
	// actual Task owner before the supported continuation; it accepts no output.
	delivery, err := deliverOf(f.workflow, testContext, f.plan)
	if err != nil || progress(t, delivery, "a").Delivery != capability.WorkflowDeliveryAcknowledged || progress(t, delivery, "a").Accepted {
		t.Fatalf("terminal delivery: %+v %v", delivery, err)
	}
	f.selectFollowup("task-a", "continue-a", 2)
	followup, err := followOf(f.workflow, testContext, f.plan, "a", capability.WorkflowFollowup{TaskID: "task-a", OperationID: "continue-a", ExpectedDispatchID: "create-a", Message: "explicit next turn"})
	if err != nil || followup.Outcome != wf.Running || followup.State != capability.WorkflowKnown {
		t.Fatalf("new dispatch: %+v %v", followup, err)
	}
	before, err := f.journal.Read(testContext, "task-a")
	if err != nil {
		t.Fatal(err)
	}
	if before.Task.DispatchID != "continue-a" || before.Task.CancelRequested || before.Task.Admission.State != task.AdmissionActive {
		t.Fatalf("followup retained old cancellation: %+v", before)
	}
	count := len(f.provider.dispatches)
	old, err := f.tasks.Read(testContext, "task-a", "create-a")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := f.tasks.Cancel(testContext, capability.WorkflowTarget{TaskID: "task-a", OperationID: "cancel-a", ExpectedDispatchID: "create-a", Reference: old.Reference}); !errors.Is(err, wf.ErrWorkflowIdentity) {
			t.Fatalf("stale target accepted: %v", err)
		}
		if _, err := cancelOf(f.workflow, testContext, f.plan); err != nil {
			t.Fatal(err)
		}
	}
	after, err := f.journal.Read(testContext, "task-a")
	if err != nil {
		t.Fatal(err)
	}
	if *after != *before || len(f.provider.dispatches) != count {
		t.Fatalf("stale cancellation changed active followup: before=%+v after=%+v dispatches=%d/%d", before, after, count, len(f.provider.dispatches))
	}
	retained, err := f.tasks.Read(testContext, "task-a", "cancel-a")
	if err != nil || retained.State != capability.WorkflowKnown || retained.Reference != old.Reference {
		t.Fatalf("original cancellation evidence changed: %+v %v", retained, err)
	}
}

func TestCompositionLostCancellationACKIsUnknownNotRequestedOrTerminal(t *testing.T) {
	f := newComposition(t, fixturePlan("a"))
	f.tick(1, capability.WorkflowAdmitNew)
	f.provider.lostDispatchACK["task-a"] = true
	r, err := cancelOf(f.workflow, testContext, f.plan)
	if err != nil {
		t.Fatal(err)
	}
	row := progress(t, r, "a")
	if row.CancelRequested || row.Cancellation != capability.WorkflowCancellationUnknown || row.State == wf.Cancelled {
		t.Fatalf("lost cancel ACK promoted: %+v", row)
	}
	f.reopen()
	for range 2 {
		r, err = cancelOf(f.workflow, testContext, f.plan)
		if err != nil || progress(t, r, "a").Cancellation != capability.WorkflowCancellationUnknown {
			t.Fatalf("reconstructed cancellation: %+v %v", r, err)
		}
	}
	if len(f.provider.dispatches) != 2 {
		t.Fatal("ambiguous cancellation resent")
	}
}

func TestTraceCancellationRestartCombinations(t *testing.T) {
	for _, first := range []string{"a", "b"} {
		for _, boundary := range []string{"cancelACK", "interruptedObserveACK", "interruptedDeliveryACK"} {
			t.Run(first+"-first/"+boundary, func(t *testing.T) {
				owner := newTracePlanOwner(t)
				f, second := traceSettledSibling(t, owner, first)
				if r := f.tick(1, capability.WorkflowAdmitNew); !reflect.DeepEqual(r.Started, []string{second}) {
					t.Fatalf("remaining single slot: %+v", r)
				}
				assertTraceSafety(t, f, owner)
				if boundary == "cancelACK" {
					f.provider.lostDispatchACK["task-"+second] = true
				}
				cancelled, err := cancelOf(f.workflow, testContext, f.plan)
				if err != nil {
					t.Fatal(err)
				}
				if boundary == "cancelACK" {
					if progress(t, cancelled, second).Cancellation != capability.WorkflowCancellationUnknown {
						t.Fatalf("lost cancellation ACK fabricated request acknowledgement: %+v", cancelled)
					}
				} else {
					if progress(t, cancelled, second).Cancellation != capability.WorkflowCancellationAcknowledged {
						t.Fatalf("known cancellation request: %+v", cancelled)
					}
					f.provider.settle("task-"+second, "create-"+second, task.Interrupted, "")
					if boundary == "interruptedObserveACK" {
						f.faults.observe = true
					}
					observed := f.tick(1, capability.WorkflowReconnect)
					if boundary == "interruptedObserveACK" {
						if progress(t, observed, second).State != wf.Unknown {
							t.Fatalf("lost interrupted observation ACK: %+v", observed)
						}
					} else {
						if progress(t, observed, second).State != wf.Cancelled {
							t.Fatalf("terminal interruption: %+v", observed)
						}
						f.delivery.lostACK = true
						r, err := deliverOf(f.workflow, testContext, f.plan)
						if err != nil {
							t.Fatal(err)
						}
						if progress(t, r, second).Delivery != capability.WorkflowDeliveryUnknown {
							t.Fatalf("lost interrupted parent ACK: %+v", r)
						}
						f.delivery.lostACK = false
					}
				}
				assertTraceSafety(t, f, owner)
				reopenTrace(t, f, owner)
				counts := assertTraceSafety(t, f, owner)
				r := f.tick(1, capability.WorkflowReconnect)
				if !progress(t, r, first).Accepted || progress(t, r, second).Accepted || len(r.Started) != 0 {
					t.Fatalf("cancellation reconstruction lost accepted sibling or supplied dependency: %+v", r)
				}
				if boundary == "cancelACK" {
					if progress(t, r, second).State != wf.Unknown || progress(t, r, second).Cancellation != capability.WorkflowCancellationUnknown {
						t.Fatalf("unknown cancellation fence lost: %+v", r)
					}
					pending, err := f.journal.Read(testContext, "task-"+second)
					if err != nil || pending.Pending != "cancel-"+second {
						t.Fatalf("pending original cancel: %+v %v", pending, err)
					}
				} else if progress(t, r, second).State != wf.Cancelled || progress(t, r, second).Cancellation != capability.WorkflowCancellationAcknowledged {
					t.Fatalf("retained interrupted dispatch: %+v", r)
				}
				if _, err := cancelOf(f.workflow, testContext, f.plan); err != nil {
					t.Fatal(err)
				}
				if next := f.tick(1, capability.WorkflowAdmitNew); len(next.Started) != 0 {
					t.Fatalf("cancelled/unknown dependency aggregated: %+v", next)
				}
				// Only the observation-ACK case has a known, as-yet undelivered
				// interruption. Its first delivery is useful work, never a retry.
				if _, err := deliverOf(f.workflow, testContext, f.plan); err != nil {
					t.Fatal(err)
				}
				after := assertTraceSafety(t, f, owner)
				if after.provider["create-"+first] != 1 || after.provider["create-"+second] != 1 || after.provider["cancel-"+second] != 1 || after.provider["create-c"] != 0 || after.parent["deliver-"+first] != 1 {
					t.Fatalf("cancellation repeated provider/sibling effect: %+v", after)
				}
				if boundary != "interruptedObserveACK" && !reflect.DeepEqual(counts, after) {
					t.Fatalf("unknown cancellation/delivery replayed: before=%+v after=%+v", counts, after)
				}
				reopenTrace(t, f, owner)
				f.tick(1, capability.WorkflowReconnect)
				if _, err := cancelOf(f.workflow, testContext, f.plan); err != nil {
					t.Fatal(err)
				}
				if _, err := deliverOf(f.workflow, testContext, f.plan); err != nil {
					t.Fatal(err)
				}
				if final := assertTraceSafety(t, f, owner); !reflect.DeepEqual(after, final) {
					t.Fatalf("second cancellation reconstruction replayed: before=%+v after=%+v", after, final)
				}
			})
		}
	}
}

func traceSettledSibling(t *testing.T, owner tracePlanOwner, first string) (*composition, string) {
	t.Helper()
	second := "b"
	if first == "b" {
		second = "a"
	}
	f := newTraceComposition(t, owner)
	f.composer.blocked[second] = true
	f.provider.immediate["task-"+first] = client.Observation{Lifecycle: task.Completed, Result: strings.ToUpper(first)}
	initial := f.tick(1, capability.WorkflowAdmitNew)
	if !reflect.DeepEqual(initial.Started, []string{first}) || !progress(t, initial, first).Accepted {
		t.Fatalf("first sibling did not retain output: %+v", initial)
	}
	assertTraceSafety(t, f, owner)
	r, err := deliverOf(f.workflow, testContext, f.plan)
	if err != nil {
		t.Fatal(err)
	}
	if progress(t, r, first).Delivery != capability.WorkflowDeliveryAcknowledged {
		t.Fatalf("first sibling not delivered: %+v", r)
	}
	assertTraceSafety(t, f, owner)
	delete(f.composer.blocked, second)
	return f, second
}

func TestCancelOperationReturnsReportResultAndNoResultForInvalidPlan(t *testing.T) {
	f := newComposition(t, fixturePlan("a"))
	out, err := f.workflow.Cancel(testContext, app.CancelCommand{Plan: f.plan})
	if err != nil || out == nil || out.Report.WorkflowID != f.plan.ID || len(out.Report.Steps) != 1 {
		t.Fatalf("Cancel result: %+v, %v", out, err)
	}
	if out, err := f.workflow.Cancel(testContext, app.CancelCommand{}); out != nil || !errors.Is(err, wf.ErrWorkflowInvalid) {
		t.Fatalf("invalid plan: %+v, %v", out, err)
	}
}
