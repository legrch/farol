package task_test

// Common framed desktop transport, actual Chat parent and retained Go Task
// profile/facades. Storage, host authority and Codex net.Pipe remain CPU doubles;
// these tests do not qualify native startup, an account or a live provider.
import (
	"context"
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/bind"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/delegation"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/tests/support/taskfixture"
)

func taskSurfaceBody(t *testing.T, h *wire.TaskHandle, request any) string {
	t.Helper()
	body := map[string]any{"handleId": h.HandleId}
	if request != nil {
		body["request"] = request
	}
	switch request.(type) {
	case wire.TaskCreate, wire.TaskContinue, wire.TaskResume, wire.TaskMessage:
		body["deadlineMillis"] = strconv.FormatInt(time.Now().Add(29*time.Second).UnixMilli(), 10)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// TaskSurface pairs the delegation surface with the profile it was composed
// over and the address map it retains its selections in.
type TaskSurface struct {
	*delegation.Surface[capability.ProfileTurn]
	profile *TaskProfile
	handles map[string]*delegation.Ingress
}

func NewTaskSurface(profile *TaskProfile) (*TaskSurface, error) {
	handles := make(map[string]*delegation.Ingress)
	surface, err := delegation.NewSurface[capability.ProfileTurn](profile.product(), handles)
	if err != nil {
		return nil, err
	}
	return &TaskSurface{surface, profile, handles}, nil
}

func (s *TaskSurface) SelectCodex(ctx context.Context, in CodexTaskTurn) (*wire.TaskHandle, error) {
	return s.Surface.SelectCodex(ctx, in.turn())
}

// Methods opens the ten methods as boot would.
func (s *TaskSurface) Methods() map[string]envelope.Method {
	methods, err := invocation.Open(bind.Delegation(s.Surface))
	if err != nil {
		panic(err)
	}
	return methods
}

func TestTaskSurfaceCommonConnectionRetainsExactTurnFacades(t *testing.T) {
	f := taskProfileTestSetup(t, false)
	taskProgressEnable(f.task)
	ctx := context.Background()
	s, err := NewTaskSurface(f.profile)
	if err != nil {
		t.Fatal(err)
	}
	h, err := s.SelectCodex(ctx, f.input)
	if err != nil || h == nil || len(s.handles) != 1 || f.task.Pipe.Launches.Load() != 0 || f.task.Store.Snapshot != nil {
		t.Fatal("selection was not lazy", h, err)
	}
	p := taskfixture.TaskWireTestConnectMethods(t, s.Methods(), f.profile.peer)
	resolution := taskfixture.TaskWireTestData[wire.TaskResolution](t, p.Call("task.resolve", "", taskSurfaceBody(t, h, nil)), "TaskResolution")
	if !resolution.Capabilities.Create || !resolution.Capabilities.Continue || resolution.Capabilities.Resume || resolution.Capabilities.Cancel {
		t.Fatal("routed capability invented", resolution)
	}
	created := taskfixture.TaskWireTestData[wire.TaskMutation](t, p.Call("task.create", "create", taskSurfaceBody(t, h, wire.TaskCreate{Message: "first routed task"})), "TaskMutation")
	if created.OperationId != "create" || created.Receipt.Reference.ThreadId == nil || created.Receipt.Reference.TurnId == nil {
		t.Fatal(created)
	}

	includeResult := true
	progress := taskfixture.TaskWireTestData[wire.TaskObservation](t, p.Call("task.observation.read", "", taskSurfaceBody(t, h, wire.TaskObservationRequest{DispatchId: "create", IncludeResult: &includeResult})), "TaskObservation")
	if progress.Lifecycle != "running" || progress.Retained || progress.Result != "" || len(progress.Events) != 5 || f.task.Pipe.Count("thread/read") != 0 {
		t.Fatal("routed progress was lost or promoted to terminal result", progress)
	}
	f.task.Pipe.Complete(*created.Receipt.Reference.TurnId)
	_ = taskfixture.TaskWireTestData[wire.TaskStatus](t, p.Call("task.observe", "", taskSurfaceBody(t, h, nil)), "TaskStatus")
	in := f.input
	in.Scope.TaskEpoch = 2
	in.Scope.TurnID = "follow-up"
	h2, err := s.SelectCodex(ctx, in)
	if err != nil || h2 == nil || h2.HandleId == h.HandleId || f.profile.retained().Tasks != 1 || len(f.profile.ownedClients()) != 1 {
		t.Fatal("new turn replaced original owner/client", h2, err)
	}
	continued := taskfixture.TaskWireTestData[wire.TaskMutation](t, p.Call("task.continue", "follow", taskSurfaceBody(t, h2, wire.TaskContinue{DispatchId: "create", Message: "same exact task"})), "TaskMutation")
	if continued.Receipt.Reference.ThreadId == nil || *continued.Receipt.Reference.ThreadId != *created.Receipt.Reference.ThreadId || continued.Receipt.Reference.TurnId == nil || *continued.Receipt.Reference.TurnId != "turn-2" {
		t.Fatal("routed follow-up changed lineage", continued)
	}
	continuedProgress := taskfixture.TaskWireTestData[wire.TaskObservation](t, p.Call("task.observation.read", "", taskSurfaceBody(t, h2, wire.TaskObservationRequest{DispatchId: "follow"})), "TaskObservation")
	if len(continuedProgress.Events) != 5 || continuedProgress.Next.StreamId == progress.Next.StreamId {
		t.Fatal("next facade reused or lost original event stream", continuedProgress)
	}
	result := taskfixture.TaskWireTestData[wire.TaskDispatch](t, p.Call("task.result", "", taskSurfaceBody(t, h2, wire.TaskDispatchRequest{DispatchId: "create"})), "TaskDispatch")
	if result.Text != "retained turn-1" {
		t.Fatal("old dispatch result lost", result)
	}
	stale := p.Call("task.create", "stale", taskSurfaceBody(t, h, wire.TaskCreate{Message: "old facade cannot impersonate next turn"}))
	if stale.Result == nil || stale.Result.Status == "ok" {
		t.Fatal("old handle was reselected", stale)
	}
	if f.task.Pipe.Count("thread/start") != 1 || f.task.Pipe.Count("turn/start") != 2 || f.task.Pipe.Launches.Load() != 1 {
		t.Fatal("routing created another provider lifetime/effect")
	}
	if err = f.profile.Close(ctx); err != nil {
		t.Fatal(err)
	}
	closed := p.Call("task.resolve", "", taskSurfaceBody(t, h2, nil))
	if closed.Result == nil || closed.Result.Status != "unavailable" {
		t.Fatal("closed profile exposed facade", closed)
	}
}

// A Chat task is never stopped through its lifetime, whose write hook refuses
// it: even a granted selection offers no stop, and asking admits nothing.
func TestTaskSurfaceNeverOffersStopToAChatTask(t *testing.T) {
	f := taskProfileTestSetup(t, false)
	selected := f.task.Pipe.Selection
	f.input.Interrupt = codexclient.InterruptQualification{Selection: selected, Witness: codexclient.InterruptSchemaWitness{Kind: codexclient.InterruptSchemaKind, Protocol: selected.Protocol, BaseSchemaSHA256: selected.SchemaSHA256, SchemaSHA256: strings.Repeat("f", 64)}}
	ctx := context.Background()
	s, err := NewTaskSurface(f.profile)
	if err != nil {
		t.Fatal(err)
	}
	h, err := s.SelectCodex(ctx, f.input)
	if err != nil {
		t.Fatal(err)
	}
	p := taskfixture.TaskWireTestConnectMethods(t, s.Methods(), f.profile.peer)
	resolution := taskfixture.TaskWireTestData[wire.TaskResolution](t, p.Call("task.resolve", "", taskSurfaceBody(t, h, nil)), "TaskResolution")
	if !resolution.Capabilities.Create || !resolution.Capabilities.Message || resolution.Capabilities.Cancel {
		t.Fatal("stop offered to a Chat task", resolution)
	}
	_ = taskfixture.TaskWireTestData[wire.TaskMutation](t, p.Call("task.create", "create", taskSurfaceBody(t, h, wire.TaskCreate{Message: "running task"})), "TaskMutation")
	if out, err := s.handles[h.HandleId].Control().Cancel(ctx, controlct.CancelRequest{OperationID: "stop", TaskID: f.input.Scope.TaskID}); err == nil {
		t.Fatal("stop of a Chat task admitted", out)
	}
	status := taskfixture.TaskWireTestData[wire.TaskStatus](t, p.Call("task.observe", "", taskSurfaceBody(t, h, nil)), "TaskStatus")
	if status.PendingOperationId != nil || status.Lifecycle != "running" || f.task.Pipe.Count("turn/interrupt") != 0 {
		t.Fatal("refused stop left a trace", status)
	}
}

func TestTaskSurfaceBodiesCannotSelectAuthorityOrAnotherLifetime(t *testing.T) {
	f := taskProfileTestSetup(t, false)
	s, err := NewTaskSurface(f.profile)
	if err != nil {
		t.Fatal(err)
	}
	h, err := s.SelectCodex(context.Background(), f.input)
	if err != nil {
		t.Fatal(err)
	}
	p := taskfixture.TaskWireTestConnectMethods(t, s.Methods(), f.profile.peer)
	for i, body := range []string{
		`{"handleId":"missing","request":{"message":"must not dispatch"}}`,
		`{"handleId":"` + h.HandleId + `","request":{"message":"x","model":"other"}}`,
		`{"handleId":"` + h.HandleId + `","request":{"message":"x"},"taskEpoch":"99"}`,
		`{"handleId":"` + h.HandleId + `","request":{"message":"x"},"handleId":"other"}`,
		`{"message":"single-facade body must not reach routed surface"}`,
	} {
		r := p.Call("task.create", string(rune('a'+i)), body)
		if r.Result != nil && r.Result.Status == "ok" {
			t.Fatal("unselected authority accepted", body, r)
		}
	}
	p.Scope.BackendGeneration = "other-backend"
	r := p.Call("task.create", "crossed", taskSurfaceBody(t, h, wire.TaskCreate{Message: "wrong context"}))
	if r.Result != nil && r.Result.Status == "ok" {
		t.Fatal("crossed backend accepted", r)
	}
	if f.task.Pipe.Launches.Load() != 0 || f.task.Store.Snapshot != nil {
		t.Fatal("invalid body reached provider or published admission")
	}
}

func TestTaskSurfaceLostACKReconnectReadsOriginalWithoutSend(t *testing.T) {
	f := taskProfileTestSetup(t, true)
	s, err := NewTaskSurface(f.profile)
	if err != nil {
		t.Fatal(err)
	}
	h, err := s.SelectCodex(context.Background(), f.input)
	if err != nil {
		t.Fatal(err)
	}
	p := taskfixture.TaskWireTestConnectMethods(t, s.Methods(), f.profile.peer)
	_ = p.Call("task.create", "lost", taskSurfaceBody(t, h, wire.TaskCreate{Message: "one original effect"}))
	reconnected := taskfixture.TaskWireTestConnectMethods(t, s.Methods(), f.profile.peer)
	operation := taskfixture.TaskWireTestData[wire.TaskOperation](t, reconnected.Call("task.operation.status", "", taskSurfaceBody(t, h, wire.TaskOperationRequest{OperationId: "lost"})), "TaskOperation")
	if operation.OperationId != "lost" || operation.Receipt.State != "outcome_unknown" {
		t.Fatal("unknown operation reinterpreted", operation)
	}
	_ = reconnected.Call("task.create", "changed-id", taskSurfaceBody(t, h, wire.TaskCreate{Message: "never replace unknown"}))
	if f.task.Pipe.Count("thread/start") != 1 || f.task.Pipe.Count("turn/start") != 1 || f.task.Pipe.Launches.Load() != 1 {
		t.Fatal("routed reconnect retried provider mutation")
	}
}

func TestTaskSurfaceRefusalsNameTheirCode(t *testing.T) {
	absent, err := NewTaskSurface(nil)
	if absent != nil {
		t.Fatal("surface without a profile")
	}
	runtimeFailure(t, err, "TASK_RUNTIME_OWNER_UNAVAILABLE")
	f := taskProfileTestSetup(t, false)
	s, err := NewTaskSurface(f.profile)
	if err != nil {
		t.Fatal(err)
	}
	missing := envelope.Request{RequestID: "request", Body: json.RawMessage(`{"handleId":"missing"}`)}
	out, err := s.Methods()["task.resolve"].Handle(context.Background(), missing)
	if err != nil || out == nil || out.Status != "refused" || out.Code != "TASK_NOT_FOUND" {
		t.Fatal("unknown address", out, err)
	}
	for n := range 4095 {
		s.handles[strconv.Itoa(n)] = nil
	}
	if h, err := s.SelectCodex(context.Background(), f.input); err != nil || h == nil {
		t.Fatal("last address refused", err)
	}
	next := f.input
	next.Scope.TaskEpoch, next.Scope.TurnID = 2, "beyond-limit"
	h, err := s.SelectCodex(context.Background(), next)
	if h != nil || len(s.handles) != 4096 {
		t.Fatal("address bound exceeded", h)
	}
	runtimeFailure(t, err, "TASK_RUNTIME_UNAVAILABLE")
	if err = f.profile.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	out, err = s.Methods()["task.resolve"].Handle(context.Background(), missing)
	if err != nil || out == nil || out.Status != "unavailable" || out.Code != "TASK_RUNTIME_OWNER_UNAVAILABLE" {
		t.Fatal("closed profile", out, err)
	}
	_, err = s.SelectCodex(context.Background(), next)
	runtimeFailure(t, err, "TASK_RUNTIME_OWNER_UNAVAILABLE")
}

// Hermetic deadline coverage: controlled CPU ports and in-memory framing only.
func taskDeadlineBody(t *testing.T, handle string, deadline any) json.RawMessage {
	t.Helper()
	body := map[string]any{"handleId": handle, "request": wire.TaskCreate{Message: "initial"}}
	if deadline != nil {
		body["deadlineMillis"] = deadline
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestTaskSurfaceDeadlineRejectsBeforeQualificationOrAdmission(t *testing.T) {
	f := taskProfileTestSetup(t, false)
	s, err := NewTaskSurface(f.profile)
	if err != nil {
		t.Fatal(err)
	}
	h, err := s.SelectCodex(context.Background(), f.input)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, method := range []string{"task.create", "task.continue", "task.resume", "task.message"} {
		for _, value := range []any{nil, 1790000000000, "", "0", "-1", "01", "1.5", "NaN", "9223372036854775808", strconv.FormatInt(now.Add(-time.Second).UnixMilli(), 10), strconv.FormatInt(now.Add(time.Second).UnixMilli(), 10), strconv.FormatInt(now.Add(31*time.Second).UnixMilli(), 10)} {
			r := envelope.Request{RequestID: "deadline-request", OperationID: "create-1", Body: taskDeadlineBody(t, h.HandleId, value)}
			if method != "task.create" {
				body := map[string]any{"handleId": h.HandleId, "request": map[string]any{"dispatchId": "dispatch", "message": "continue"}}
				if value != nil {
					body["deadlineMillis"] = value
				}
				r.Body, err = json.Marshal(body)
				if err != nil {
					t.Fatal(err)
				}
			}
			out, err := s.Methods()[method].Handle(context.Background(), r)
			if err != nil || out == nil || out.Status != "refused" || out.Code != "invalid_ingress_request" {
				t.Fatalf("invalid deadline %v did not refuse: %v %v", value, out, err)
			}
		}
	}
	if f.task.Pipe.Launches.Load() != 0 || f.task.Store.Snapshot != nil {
		t.Fatal("deadline refusal reached qualification or durable admission")
	}
}

func taskEffectContext(parent context.Context, millis string, now time.Time) (context.Context, context.CancelFunc, error) {
	return budget.New(func() time.Time { return now }, context.WithDeadline).Effect(parent, millis)
}

type taskDeadlineCodexBoundary struct {
	codexclient.Boundary
	t        *testing.T
	want     time.Time
	ceiling  time.Duration
	observed []time.Time
}

func (b *taskDeadlineCodexBoundary) Verify(ctx context.Context, selected codexclient.Selection) error {
	deadline, ok := ctx.Deadline()
	if !ok || (b.ceiling == 0 && !deadline.Equal(b.want)) || (b.ceiling > 0 && time.Until(deadline) > b.ceiling) {
		b.t.Errorf("original selected provider has %v; want execution deadline %v", deadline, b.want)
	}
	b.observed = append(b.observed, deadline)
	return b.Boundary.Verify(ctx, selected)
}

// Exercise the production TaskRuntime injection and the original Codex client.
func TestTaskSurfaceDeadlineReachesOriginalCodexQualificationAndDispatch(t *testing.T) {
	f := taskProfileTestSetup(t, false)
	deadline := time.Now().Add(2500 * time.Millisecond).Truncate(time.Millisecond)
	boundary := &taskDeadlineCodexBoundary{Boundary: f.task.Pipe, t: t, want: deadline.Add(-2 * time.Second)}
	f.profile.clients.New = func(selected codexclient.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (*codexclient.Client, error) {
		selection := selected.Selection
		return codexclient.New(codexclient.Options{Selection: selection, Followup: selected.Followup, Interrupt: selected.Interrupt, Boundary: boundary, Now: func() time.Time { return selection.GrantedAt.Add(time.Minute) }, Recheck: grant, RecheckDispatch: dispatch})
	}
	s, err := NewTaskSurface(f.profile)
	if err != nil {
		t.Fatal(err)
	}
	h, err := s.SelectCodex(context.Background(), f.input)
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.Methods()["task.create"].Handle(context.Background(), envelope.Request{RequestID: "original-request", OperationID: "original-operation", Body: taskDeadlineBody(t, h.HandleId, strconv.FormatInt(deadline.UnixMilli(), 10))})
	if err != nil || out == nil || out.Status != "ok" {
		t.Fatal(out, err)
	}
	var mutation wire.TaskMutation
	if json.Unmarshal(out.Data, &mutation) != nil || mutation.OperationId != "original-operation" || mutation.Receipt.Reference.ThreadId == nil || mutation.Receipt.Reference.TurnId == nil {
		t.Fatal("deadline mapping changed original operation/lineage", string(out.Data))
	}
	if len(boundary.observed) < 2 || len(f.profile.ownedClients()) != 1 || f.task.Pipe.Count("thread/start") != 1 || f.task.Pipe.Count("turn/start") != 1 {
		t.Fatal("qualification/dispatch did not retain original selected client")
	}
}

type taskDeadlineProviderTest struct {
	client.Provider
	support  func(context.Context) error
	dispatch func(context.Context, client.Dispatch, func(task.Reference) error) (task.Receipt, error)
}

func (p *taskDeadlineProviderTest) Supports(ctx context.Context, b task.Binding) (task.Capabilities, error) {
	if err := p.support(ctx); err != nil {
		return task.Capabilities{}, err
	}
	return p.Provider.Supports(ctx, b)
}

func (p *taskDeadlineProviderTest) DispatchObserved(ctx context.Context, d client.Dispatch, progress func(task.Reference) error, _ func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
	return p.dispatch(ctx, d, progress)
}

type taskDeadlineJournalTest struct {
	*taskfixture.TaskRuntimeTestMemory
	t          *testing.T
	settlement time.Time
	execution  time.Time
	finish     bool
}

func (j *taskDeadlineJournalTest) Finish(ctx context.Context, id string, receipt task.Receipt, next task.Task) error {
	deadline, ok := ctx.Deadline()
	if !ok || !deadline.Equal(j.settlement) {
		j.t.Fatal("journal lost original settlement budget", deadline, j.settlement)
	}
	// Simulate a durable settlement which completes after execution has ended.
	timer := time.NewTimer(time.Until(j.execution) + 10*time.Millisecond)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
		return ctx.Err()
	}
	if ctx.Err() != nil {
		j.t.Fatal("provider context cancellation cancelled settlement")
	}
	j.finish = true
	return j.TaskRuntimeTestMemory.Finish(ctx, id, receipt, next)
}

func TestTaskSurfaceDeadlineSettlementAndLostACKRetainOriginalOwner(t *testing.T) {
	for _, mode := range []string{"ack-before-execution", "ack-after-execution", "lost-ack"} {
		t.Run(mode, func(t *testing.T) {
			f := taskRuntimeTestNewFixture(t, task.Codex)
			deadline := time.Now().Add(2100 * time.Millisecond).Truncate(time.Millisecond)
			executionDeadline := deadline.Add(-2 * time.Second)
			journal := &taskDeadlineJournalTest{TaskRuntimeTestMemory: f.journal, t: t, settlement: deadline, execution: executionDeadline}
			owner, err := taskrepo.New(journal, "task")
			if err != nil {
				t.Fatal(err)
			}
			route, err := owner.Select(f.route.Selection())
			if err != nil {
				t.Fatal(err)
			}
			dispatched := 0
			provider := &taskDeadlineProviderTest{Provider: f.provider, support: func(ctx context.Context) error {
				actual, _ := ctx.Deadline()
				if !actual.Equal(executionDeadline) {
					t.Fatal("Supports reset execution budget", actual)
				}
				return nil
			}, dispatch: func(ctx context.Context, d client.Dispatch, record func(task.Reference) error) (task.Receipt, error) {
				dispatched++
				actual, _ := ctx.Deadline()
				if !actual.Equal(executionDeadline) || d.Intent.OperationID != "create-1" {
					t.Fatal("Dispatch renewed deadline/identity", actual, d.Intent)
				}
				if err := record(taskRuntimeTestRef(task.Codex, "turn-1", "create-1")); err != nil {
					return task.Receipt{}, err
				}
				if mode != "ack-before-execution" {
					<-ctx.Done()
				}
				if mode == "lost-ack" {
					return task.Receipt{}, ctx.Err()
				}
				return task.Receipt{State: task.Known, Reference: taskRuntimeTestRef(task.Codex, "turn-1", "create-1"), Lifecycle: task.Running}, nil
			}}
			runtime, err := taskRuntime(taskfixture.TaskRuntimeInputs{Route: route, Binding: f.taskRuntimeTestAuthority.Binding, Authority: f.taskRuntimeTestAuthority}, provider)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel, err := taskEffectContext(context.Background(), strconv.FormatInt(deadline.UnixMilli(), 10), time.Now())
			if err != nil {
				t.Fatal(err)
			}
			defer cancel()
			out, err := runtime.Control().Create(ctx, f.createRequest())
			if err != nil || out == nil || dispatched != 1 {
				t.Fatal(out, err, dispatched)
			}
			if mode == "lost-ack" {
				if out.Receipt.State != controlct.Uncertain || journal.finish {
					t.Fatal("lost ACK falsely settled/refused", out)
				}
				retained, err := runtime.Control().Operation(context.Background(), controlct.OperationRequest{OperationID: "create-1"})
				if err != nil || retained.Lineage.ThreadID != "thread-exact" || retained.OperationID != "create-1" {
					t.Fatal(retained, err)
				}
				_, _ = runtime.Control().Create(context.Background(), f.createRequest())
				if dispatched != 1 {
					t.Fatal("unknown operation replayed")
				}
			} else if out.Receipt.State != controlct.Known || !journal.finish {
				t.Fatal("valid ACK lost reserved settlement context", out)
			}
		})
	}
}

// Hermetic deadline coverage: controlled CPU ports and in-memory framing only.
func TestTaskSurfaceQueuedEffectCannotRenewItsOriginalDeadline(t *testing.T) {
	for _, method := range []string{"task.create", "task.message"} {
		t.Run(method, func(t *testing.T) {
			f := taskProfileTestSetup(t, false)
			s, err := NewTaskSurface(f.profile)
			if err != nil {
				t.Fatal(err)
			}
			h, err := s.SelectCodex(context.Background(), f.input)
			if err != nil {
				t.Fatal(err)
			}
			methods := s.Methods()
			if method == "task.message" {
				if _, err := s.handles[h.HandleId].Create(context.Background(), "create", taskfixture.TaskIngressCreateRequest{Message: "original active task"}); err != nil {
					t.Fatal(err)
				}
			}
			before, err := f.task.Store.Read(context.Background(), "task")
			if err != nil {
				t.Fatal(err)
			}
			entered, release := make(chan struct{}), make(chan struct{})
			methods["task.resolve"] = envelope.Method{Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) {
				close(entered)
				<-release
				return &envelope.Outcome{Status: "unavailable", Code: "controlled_queue_holder"}, nil
			}}
			peer := taskfixture.TaskWireTestConnectMethods(t, methods, f.profile.peer)
			write := func(request wire.Request) error {
				raw, err := json.Marshal(request)
				if err != nil {
					return err
				}
				return ipc.WriteFrame(peer.In, raw)
			}
			first := wire.Request{Jsonrpc: "2.0", Id: peer.NextID(), Method: "task.resolve", Params: wire.Call{Context: &peer.Scope, Body: json.RawMessage(taskSurfaceBody(t, h, nil))}}
			if err := write(first); err != nil {
				t.Fatal(err)
			}
			<-entered
			// Only 50 ms of the execution window remains. While the original framed
			// request waits behind the selected serialized owner, that window expires.
			deadline := time.Now().Add(2050 * time.Millisecond).Truncate(time.Millisecond)
			op := "original-queued-operation"
			body := taskDeadlineBody(t, h.HandleId, strconv.FormatInt(deadline.UnixMilli(), 10))
			if method == "task.message" {
				body, err = json.Marshal(map[string]any{"handleId": h.HandleId, "deadlineMillis": strconv.FormatInt(deadline.UnixMilli(), 10), "request": map[string]any{"dispatchId": "create", "message": "must expire in the original queue"}})
				if err != nil {
					t.Fatal(err)
				}
			}
			queued := wire.Request{Jsonrpc: "2.0", Id: peer.NextID(), Method: method, Params: wire.Call{Context: &peer.Scope, OperationId: &op, Body: body}}
			writeDone := make(chan error, 1)
			go func() { writeDone <- write(queued) }()
			timer := time.NewTimer(time.Until(deadline.Add(-2*time.Second)) + 10*time.Millisecond)
			<-timer.C
			close(release)
			if _, err := ipc.ReadFrame(peer.Out); err != nil {
				t.Fatal(err)
			}
			if err := <-writeDone; err != nil {
				t.Fatal(err)
			}
			raw, err := ipc.ReadFrame(peer.Out)
			if err != nil {
				t.Fatal(err)
			}
			var response wire.Response
			if json.Unmarshal(raw, &response) != nil || response.Id == nil || *response.Id != queued.Id || response.Result == nil || response.Result.Status != "refused" || response.Result.OperationId == nil || *response.Result.OperationId != op {
				t.Fatal("queue renewed deadline/identity", string(raw))
			}
			after, err := f.task.Store.Read(context.Background(), "task")
			admitted, opErr := f.task.Store.Lookup(context.Background(), op)
			if err != nil || opErr != nil || !reflect.DeepEqual(after, before) || admitted != nil || f.task.Pipe.Count("turn/steer") != 0 || (method == "task.create" && f.task.Pipe.Launches.Load() != 0) {
				t.Fatal("expired queued operation reached admission/provider", after, admitted, err, opErr)
			}
		})
	}
}

func TestTaskSurfaceQualificationConsumesExecutionButNotSettlementReserve(t *testing.T) {
	for _, ignoresDeadline := range []bool{false, true} {
		t.Run(strconv.FormatBool(ignoresDeadline), func(t *testing.T) {
			f := taskRuntimeTestNewFixture(t, task.Codex)
			deadline := time.Now().Add(2100 * time.Millisecond).Truncate(time.Millisecond)
			ctx, cancel, err := taskEffectContext(context.Background(), strconv.FormatInt(deadline.UnixMilli(), 10), time.Now())
			if err != nil {
				t.Fatal(err)
			}
			defer cancel()
			provider := &taskDeadlineProviderTest{Provider: f.provider, support: func(execution context.Context) error {
				actual, _ := execution.Deadline()
				if !actual.Equal(deadline.Add(-2 * time.Second)) {
					t.Fatal("qualification reset original execution deadline", actual)
				}
				<-execution.Done()
				if ignoresDeadline {
					return nil
				}
				return execution.Err()
			}, dispatch: func(context.Context, client.Dispatch, func(task.Reference) error) (task.Receipt, error) {
				t.Fatal("expired qualification reached effects")
				return task.Receipt{}, nil
			}}
			runtime, err := taskRuntime(taskfixture.TaskRuntimeInputs{Route: f.route, Binding: f.taskRuntimeTestAuthority.Binding, Authority: f.taskRuntimeTestAuthority}, provider)
			if err != nil {
				t.Fatal(err)
			}
			_, err = runtime.Control().Create(ctx, f.createRequest())
			if err == nil || ctx.Err() != nil || f.journal.Snapshot != nil {
				t.Fatal("qualification renewed budget, consumed reserve or admitted effect", err, ctx.Err())
			}
			// A cancellation is retained as cancellation/unknown, not a fake refusal.
			taskRuntimeTestRequireFailure(t, err, "TASK_REQUEST_CANCELLED")
		})
	}
}

func TestTaskSurfaceDeadlineKeepsExistingCodexAndGrantCeilings(t *testing.T) {
	for _, cap := range []time.Duration{20 * time.Second, 2 * time.Second} {
		t.Run(cap.String(), func(t *testing.T) {
			f := taskProfileTestSetup(t, false)
			deadline := time.Now().Add(29 * time.Second).Truncate(time.Millisecond)
			boundary := &taskDeadlineCodexBoundary{Boundary: f.task.Pipe, t: t, ceiling: cap}
			f.profile.clients.New = func(selected codexclient.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (*codexclient.Client, error) {
				selection := selected.Selection
				now := selection.GrantedAt.Add(time.Minute)
				if cap < 20*time.Second {
					now = selection.ExpiresAt.Add(-cap)
				}
				return codexclient.New(codexclient.Options{Selection: selection, Followup: selected.Followup, Interrupt: selected.Interrupt, Boundary: boundary, Now: func() time.Time { return now }, Recheck: grant, RecheckDispatch: dispatch})
			}
			s, err := NewTaskSurface(f.profile)
			if err != nil {
				t.Fatal(err)
			}
			h, err := s.SelectCodex(context.Background(), f.input)
			if err != nil {
				t.Fatal(err)
			}
			out, err := s.Methods()["task.create"].Handle(context.Background(), envelope.Request{RequestID: "original-request", OperationID: "original-operation", Body: taskDeadlineBody(t, h.HandleId, strconv.FormatInt(deadline.UnixMilli(), 10))})
			if err != nil || out == nil || out.Status != "ok" || len(boundary.observed) < 2 {
				t.Fatal("existing provider ceiling/composition failed", out, err, boundary.observed)
			}
		})
	}
}
