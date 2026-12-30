package task_test

// Source-only aggregate: shipping TaskRuntime, Service, Owner and concrete Codex
// Client; existing atomic memory backing port and a strict net.Pipe RPC script.
// No native socket/process, filesystem qualification, account or inference.
import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/boot/container"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	"github.com/legrch/farol/tests/support/taskfixture"
)

func taskIngressTestSetup(t *testing.T, drop bool) *taskfixture.TaskIngressTestFixture {
	return taskIngressTestSetupProfile(t, drop, "fixture-profile")
}

// taskIngressTestSetupProfile composes through the container, with a
// selection that grants the full shell.
func taskIngressTestSetupProfile(t *testing.T, drop bool, profile string) *taskfixture.TaskIngressTestFixture {
	t.Helper()
	return taskfixture.TaskIngressTestSetupProfile(t, container.NewTaskIngress, drop, profile, func(s *codexclient.Selection) { s.FullShell = true })
}

// taskRuntimeTestFailure expects what refuses the composition of a turn.
func taskRuntimeTestFailure(t *testing.T, err error, code string) {
	t.Helper()
	var failure *taskfixture.TaskRuntimeFailure
	if !errors.As(err, &failure) || failure.Code != code {
		t.Fatalf("error=%v want=%s", err, code)
	}
}

func taskIngressTestFailure(t *testing.T, err error, code string) {
	t.Helper()
	var failure *taskfixture.TaskIngressFailure
	if !errors.As(err, &failure) || failure.Code != code {
		t.Fatalf("error=%v want=%s", err, code)
	}
}

func TestTaskIngressConcreteCodexCreateObserveResultFollowup(t *testing.T) {
	f := taskIngressTestSetup(t, false)
	ctx := context.Background()
	if f.Pipe.Launches.Load() != 0 {
		t.Fatal("constructor connected")
	}
	resolved, err := f.Ingress.Resolve(ctx)
	if err != nil || !resolved.Capabilities.Create || !resolved.Capabilities.Continue || !resolved.Capabilities.Message || resolved.Capabilities.Cancel || resolved.Binding.Model != "fixture-model" {
		t.Fatal(resolved, err)
	}
	created, err := f.Ingress.Create(ctx, "create-1", taskfixture.TaskIngressCreateRequest{Message: "bounded source task"})
	if err != nil || created.Receipt.State != controlct.Known || created.Receipt.Reference.TurnID != "turn-1" {
		t.Fatal(created, err)
	}
	reads := f.Pipe.Count("thread/read")
	running, err := f.Ingress.Status(ctx, taskfixture.TaskIngressDispatchRequest{DispatchID: "create-1"})
	if err != nil || running.Lifecycle != controlct.Running || running.Pending || running.Retained || f.Pipe.Count("thread/read") != reads {
		t.Fatal(running, err)
	}
	f.Pipe.Complete("turn-1")
	observed, err := f.Ingress.Observe(ctx)
	if err != nil || observed.DispatchID != "create-1" || observed.Lifecycle != controlct.Completed {
		snapshot, _ := f.Store.Read(ctx, "task")
		f.Pipe.Mu.Lock()
		replyError := f.Pipe.ReplyError
		f.Pipe.Mu.Unlock()
		t.Fatalf("observe=%+v error=%v script=%s read=%d turns=%d items=%d snapshot=%+v", observed, err, replyError, f.Pipe.Count("thread/read"), f.Pipe.Count("thread/turns/list"), f.Pipe.Count("thread/items/list"), snapshot)
	}
	first, err := f.Ingress.Result(ctx, taskfixture.TaskIngressDispatchRequest{DispatchID: "create-1"})
	if err != nil || !first.Retained || first.Text != "retained turn-1" || first.Reference.TurnID != "turn-1" || first.Delivery != "not_observed" {
		t.Fatal(first, err)
	}
	old := f.Ingress
	f.SelectTurn(t, 2)
	followed, err := f.Ingress.Continue(ctx, "follow-2", taskfixture.TaskIngressContinueRequest{DispatchID: "create-1", Message: "bounded follow-up"})
	if err != nil || followed.Receipt.Reference.ThreadID != created.Receipt.Reference.ThreadID || followed.Receipt.Reference.TurnID != "turn-2" {
		t.Fatal(followed, err)
	}
	op, _ := f.Store.Lookup(ctx, "follow-2")
	if op.Intent.Admission.TaskEpoch != 2 || op.Intent.Admission.TurnID != "farol-turn-2" || op.Intent.Expected.TurnID != "turn-1" || op.Intent.Binding != f.Authority.Binding {
		t.Fatal(op)
	}
	reads = f.Pipe.Count("thread/read")
	historical, err := f.Ingress.Result(ctx, taskfixture.TaskIngressDispatchRequest{DispatchID: "create-1"})
	if err != nil || *historical != *first || f.Pipe.Count("thread/read") != reads {
		t.Fatal("latest substituted for historical", historical, err)
	}
	_, err = old.Observe(ctx)
	// The existing admission capability intentionally classifies owner route
	// failures as unavailable; do not replace that boundary's error policy.
	taskIngressTestFailure(t, err, "TASK_UNAVAILABLE")
	if f.Pipe.Count("thread/read") != reads {
		t.Fatal("stale epoch observed later task")
	}
	f.Pipe.Complete("turn-2")
	if _, err = f.Ingress.Observe(ctx); err != nil {
		t.Fatal(err)
	}
	f.SelectTurn(t, 3)
	before := f.Pipe.Count("turn/start")
	_, err = f.Ingress.Continue(ctx, "follow-3", taskfixture.TaskIngressContinueRequest{DispatchID: "create-1", Message: "stale"})
	taskIngressTestFailure(t, err, "TASK_IDENTITY_MISMATCH")
	if f.Pipe.Count("turn/start") != before {
		t.Fatal("stale parent dispatched")
	}
	if f.Pipe.Count("thread/start") != 1 || before != 2 || f.Pipe.Launches.Load() != 1 {
		t.Fatal("duplicate task/connection")
	}
}

func TestTaskIngressLostACKReconnectIsRetainedAndNeverDispatches(t *testing.T) {
	f := taskIngressTestSetup(t, true)
	ctx := context.Background()
	created, err := f.Ingress.Create(ctx, "create-1", taskfixture.TaskIngressCreateRequest{Message: "bounded source task"})
	if err != nil || created.Receipt.State != controlct.Uncertain {
		t.Fatal(created, err)
	}
	before := f.Pipe.Count("turn/start")
	op, err := f.Ingress.Operation(ctx, taskfixture.TaskIngressOperationRequest{OperationID: "create-1"})
	if err != nil || op.Receipt.State != controlct.Uncertain || op.Lineage.ThreadID != "thread-exact" || op.Lineage.TurnID != "" {
		t.Fatal(op, err)
	}
	status, err := f.Ingress.Result(ctx, taskfixture.TaskIngressDispatchRequest{DispatchID: "create-1"})
	if err != nil || !status.Pending || status.Retained || status.Text != "" || status.Lifecycle != controlct.Unknown {
		t.Fatal(status, err)
	}
	_, err = f.Ingress.Observe(ctx)
	taskIngressTestFailure(t, err, "TASK_UNAVAILABLE")
	_, err = f.Ingress.Create(ctx, "replacement", taskfixture.TaskIngressCreateRequest{Message: "must not replay"})
	taskIngressTestFailure(t, err, "TASK_UNAVAILABLE")
	f.SelectTurn(t, 2)
	_, err = f.Ingress.Continue(ctx, "follow", taskfixture.TaskIngressContinueRequest{DispatchID: "create-1", Message: "must not replay"})
	taskIngressTestFailure(t, err, "TASK_UNAVAILABLE")
	retained, err := f.Ingress.Status(ctx, taskfixture.TaskIngressDispatchRequest{DispatchID: "create-1"})
	if err != nil || !retained.Pending {
		t.Fatal(retained, err)
	}
	if f.Pipe.Count("turn/start") != before || before != 1 || f.Pipe.Count("thread/start") != 1 || f.Pipe.Launches.Load() != 1 || f.Pipe.Count("thread/read") != 0 {
		t.Fatal("lost ACK caused provider replay or observation")
	}
}

func TestTaskIngressRevokedAdmissionCannotObserveOrRegrant(t *testing.T) {
	f := taskIngressTestSetup(t, false)
	ctx := context.Background()
	if _, err := f.Ingress.Create(ctx, "create-1", taskfixture.TaskIngressCreateRequest{Message: "bounded source task"}); err != nil {
		t.Fatal(err)
	}
	if err := f.Route.Revoke(ctx); err != nil {
		t.Fatal(err)
	}
	reads := f.Pipe.Count("thread/read")
	effects := f.Pipe.Count("turn/start")
	_, err := f.Ingress.Observe(ctx)
	taskIngressTestFailure(t, err, "TASK_STATE_REFUSED")
	f.Authority.ErrorRead = task.ErrState
	_, err = f.Ingress.Result(ctx, taskfixture.TaskIngressDispatchRequest{DispatchID: "create-1"})
	taskIngressTestFailure(t, err, "TASK_UNAVAILABLE")
	_, err = f.Ingress.Continue(ctx, "next", taskfixture.TaskIngressContinueRequest{DispatchID: "create-1", Message: "regrant attempt"})
	taskIngressTestFailure(t, err, "TASK_UNAVAILABLE")
	if f.Pipe.Count("thread/read") != reads || f.Pipe.Count("turn/start") != effects {
		t.Fatal("revoked epoch reached provider")
	}
}

func TestTaskIngressBodiesCannotSupplyAuthorityAndMissingPrerequisitesClassify(t *testing.T) {
	for _, body := range []any{taskfixture.TaskIngressCreateRequest{}, taskfixture.TaskIngressContinueRequest{}, taskfixture.TaskIngressDispatchRequest{}, taskfixture.TaskIngressOperationRequest{}, taskfixture.TaskIngressObservationRequest{}} {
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
	parent := controlct.Parent{ThreadID: "parent", TurnID: "parent-turn"}
	_, err := container.NewTaskIngress(taskfixture.TaskRuntimeInputs{}, parent)
	taskRuntimeTestFailure(t, err, "TASK_RUNTIME_OWNER_UNAVAILABLE")
	f := taskIngressTestSetup(t, false)
	_, err = container.NewTaskIngress(taskfixture.TaskRuntimeInputs{Route: f.Route, Binding: f.Authority.Binding, Authority: f.Authority}, parent)
	taskRuntimeTestFailure(t, err, "TASK_RUNTIME_CODEX_ADAPTER_UNAVAILABLE")
	_, err = container.NewTaskIngress(taskfixture.TaskRuntimeInputs{Route: f.Route, Binding: f.Authority.Binding, Authority: f.Authority, Codex: f.Client}, controlct.Parent{})
	taskRuntimeTestFailure(t, err, "TASK_INPUT_INVALID")
	claude := f.Authority.Binding
	claude.Provider = task.Claude
	_, err = container.NewTaskIngress(taskfixture.TaskRuntimeInputs{Route: f.Route, Binding: claude, Authority: f.Authority}, parent)
	taskRuntimeTestFailure(t, err, "TASK_RUNTIME_CLAUDE_SELECTION_UNAVAILABLE")
	if f.Pipe.Launches.Load() != 0 {
		t.Fatal("missing prerequisite probed provider")
	}
	var absent *taskfixture.TaskIngress
	_, err = absent.Status(context.Background(), taskfixture.TaskIngressDispatchRequest{DispatchID: "none"})
	taskIngressTestFailure(t, err, "TASK_UNAVAILABLE")
}

// The exact 127-byte thread/read reply uses the 16-bit extended-length form.
// Retained result reads must stay exact and cause no extra provider observation.
func TestTaskIngressConcrete127ByteReplyRetainsExactResult(t *testing.T) {
	f := taskIngressTestSetup(t, false)
	ctx := context.Background()
	if _, err := f.Ingress.Resolve(ctx); err != nil {
		t.Fatal(err)
	}
	created, err := f.Ingress.Create(ctx, "create-1", taskfixture.TaskIngressCreateRequest{Message: "bounded source task"})
	if err != nil {
		t.Fatal(err)
	}
	beforeObserve := len(f.Pipe.Methods())
	f.Pipe.Mu.Lock()
	f.Pipe.BareRead = true
	f.Pipe.Mu.Unlock()
	f.Pipe.Complete("turn-1")
	observed, err := f.Ingress.Observe(ctx)
	if err != nil || observed.DispatchID != "create-1" || observed.Lifecycle != controlct.Completed {
		t.Fatal("exact 127-byte reply did not complete observation", observed, err)
	}
	if f.Pipe.ReadReplyBytes.Load() != 127 {
		t.Fatal("boundary witness is not exactly 127 bytes", f.Pipe.ReadReplyBytes.Load())
	}
	wantMethods := []string{"thread/read", "thread/turns/list", "thread/items/list", "thread/read"}
	if got := f.Pipe.Methods()[beforeObserve:]; !reflect.DeepEqual(got, wantMethods) {
		t.Fatal("observation must check membership before and after terminal history", got)
	}
	reads := f.Pipe.Count("thread/read")
	retained, err := f.Ingress.Result(ctx, taskfixture.TaskIngressDispatchRequest{DispatchID: "create-1"})
	if err != nil || !retained.Retained || retained.Pending || retained.Text != "retained turn-1" || retained.Lifecycle != controlct.Completed || retained.Reference != created.Receipt.Reference || retained.DispatchID != "create-1" || retained.ResultEvidence == "" {
		t.Fatal("completed reply lost its exact retained evidence", retained, err)
	}
	again, err := f.Ingress.Result(ctx, taskfixture.TaskIngressDispatchRequest{DispatchID: "create-1"})
	if err != nil || *again != *retained || f.Pipe.Count("thread/read") != reads {
		t.Fatal("retained result polled or changed", again, err)
	}
	if got := f.Pipe.Methods()[beforeObserve:]; !reflect.DeepEqual(got, wantMethods) {
		t.Fatal("retained result reads added provider RPCs", got)
	}
	// One observation checks membership twice; retained result reads add no RPCs.
	if reads != 2 || f.Pipe.Count("turn/start") != 1 || f.Pipe.Count("thread/start") != 1 || f.Pipe.Launches.Load() != 1 || f.Pipe.Count("thread/turns/list") != 1 || f.Pipe.Count("thread/items/list") != 1 {
		t.Fatal("127-byte observation added dispatch/reconnect or lost terminal reads")
	}
}

func TestTaskIngressConcreteObserveRejectsLateMembershipChanges(t *testing.T) {
	for _, field := range []string{"id", "projectId", "cwd", "model"} {
		t.Run(field, func(t *testing.T) {
			f := taskIngressTestSetup(t, false)
			ctx := context.Background()
			created, err := f.Ingress.Create(ctx, "create-1", taskfixture.TaskIngressCreateRequest{Message: "bounded source task"})
			if err != nil {
				t.Fatal(err)
			}
			before, err := f.Store.Read(ctx, "task")
			if err != nil || before == nil || before.Task.Lifecycle != task.Running || before.Task.Result != "" {
				t.Fatal("missing running task baseline", before, err)
			}
			beforeOperation, err := f.Store.Lookup(ctx, "create-1")
			if err != nil || beforeOperation == nil || !beforeOperation.Settled || beforeOperation.Receipt.State != task.Known || beforeOperation.Receipt.Lifecycle != task.Running || beforeOperation.Receipt.Result != "" {
				t.Fatal("missing known running dispatch baseline", beforeOperation, err)
			}
			beforeObserve := len(f.Pipe.Methods())
			f.Pipe.Mu.Lock()
			f.Pipe.LateMembershipField = field
			f.Pipe.Mu.Unlock()
			f.Pipe.Complete("turn-1")
			observed, err := f.Ingress.Observe(ctx)
			taskIngressTestFailure(t, err, "TASK_OUTCOME_UNKNOWN")
			if observed != nil {
				t.Fatal("late membership mismatch disclosed observation", observed)
			}
			after, err := f.Store.Read(ctx, "task")
			if err != nil || after == nil || *after != *before {
				t.Fatal("late membership mismatch changed task retention", before, after, err)
			}
			afterOperation, err := f.Store.Lookup(ctx, "create-1")
			if err != nil || !reflect.DeepEqual(afterOperation, beforeOperation) {
				t.Fatal("late membership mismatch retained a final receipt", beforeOperation, afterOperation, err)
			}
			retained, err := f.Ingress.Result(ctx, taskfixture.TaskIngressDispatchRequest{DispatchID: "create-1"})
			if err != nil || retained == nil || retained.Retained || retained.Pending || retained.Text != "" || retained.ResultEvidence != "" || retained.Lifecycle != controlct.Running || retained.Reference != created.Receipt.Reference || retained.DispatchID != "create-1" || retained.Delivery != "not_observed" {
				t.Fatal("unqualified final escaped through retained result", retained, err)
			}
			wantMethods := []string{"thread/read", "thread/turns/list", "thread/items/list", "thread/read"}
			if got := f.Pipe.Methods()[beforeObserve:]; !reflect.DeepEqual(got, wantMethods) {
				t.Fatal("late membership mismatch retried or retained result polled provider", got)
			}
			if f.Pipe.Count("thread/read") != 2 || f.Pipe.Count("thread/turns/list") != 1 || f.Pipe.Count("thread/items/list") != 1 || f.Pipe.Count("turn/start") != 1 || f.Pipe.Count("thread/start") != 1 || f.Pipe.Launches.Load() != 1 {
				t.Fatal("late membership mismatch added effects/reconnect or lost terminal reads")
			}
		})
	}
}
