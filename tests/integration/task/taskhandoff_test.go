package task_test

// The handoff twins of the shared proofs that otherwise run only through the
// delegation path. Root lifetime, handoff lifetime, Task service and the concrete
// Codex RPC client are real; the journal, the grant's authority and the provider
// behind a net.Pipe stay controlled. Withdrawal of the participant that made the
// call stands where withdrawal of the Chat parent stands there.

import (
	"context"
	"errors"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	budgetcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	turncap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/turn"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	providerclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/tests/support/taskfixture"
)

type taskHandoffFixture struct {
	*taskProfileTestFixture
	grant capabilityport.HandoffGrant
	// caller is the participant of the call: its publication and lease.
	caller    capabilityport.HandoffCaller
	withdrawn atomic.Bool
}

// handoffBuild stands for the turns of composition, so that a test can wrap the
// client of each.
type handoffBuild func(capabilityport.BuildParams) (capabilityport.HandoffTurn, error)

func (b handoffBuild) Build(input capabilityport.BuildParams) (capabilityport.HandoffTurn, error) {
	return b(input)
}

func taskHandoffSetup(t *testing.T, drop bool) *taskHandoffFixture {
	t.Helper()
	return taskHandoffOver(t, taskProfileTestSetup(t, drop))
}

// taskHandoffOver serves the handoff over the lifetime of an existing fixture.
func taskHandoffOver(t *testing.T, over *taskProfileTestFixture) *taskHandoffFixture {
	t.Helper()
	f := &taskHandoffFixture{taskProfileTestFixture: over}
	f.profile.clients.New = func(selected selectionclient.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (*codexclient.Client, error) {
		selection := selected.Selection
		return codexclient.New(codexclient.Options{
			Selection:       selection,
			Followup:        selected.Followup,
			Message:         selected.Message,
			Boundary:        f.task.Pipe,
			Now:             func() time.Time { return selection.GrantedAt.Add(time.Minute) },
			Recheck:         grant,
			RecheckDispatch: dispatch,
		})
	}
	message := selectionclient.MessageQualification{
		Selection: f.input.Selection,
		Witness: selectionclient.MessageSchemaWitness{
			Kind:             selectionclient.MessageSchemaKind,
			Protocol:         f.input.Selection.Protocol,
			BaseSchemaSHA256: f.input.Selection.SchemaSHA256,
			SchemaSHA256:     strings.Repeat("9", 64),
		},
	}
	f.grant = capabilityport.HandoffGrant{
		Origin: codex.ProfileOrigin{
			ProfileID:         f.profile.peer.ProfileId,
			BackendGeneration: f.profile.peer.BackendGeneration,
			OwnerID:           "owner",
		},
		Selection: selectionclient.ProfileSelection{
			Selection: f.input.Selection,
			Followup:  f.input.Followup,
			Message:   message,
		},
		Authority: f.task.Authority,
		See:       true,
		Control:   true,
	}
	f.caller = func(context.Context) error {
		if f.withdrawn.Load() {
			return domain.ErrUnavailable
		}
		return nil
	}
	return f
}

// send claims the operation for the participant and dispatches it once, as the
// handoff service does.
func (f *taskHandoffFixture) send(t *testing.T, ctx context.Context, action task.Action, operation string) (task.Receipt, error) {
	t.Helper()
	release, err := f.profile.Claim(capabilityport.ClaimParams{
		OperationID: operation,
		Caller:      f.caller,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	effect := capabilityport.HandoffEffect{
		Action:      action,
		OperationID: operation,
		TaskID:      "task",
		Message:     "handed off " + operation,
	}
	if action == task.Create {
		b := f.input.Selection.Binding
		effect.Selection = task.Selection{
			Provider:    b.Provider,
			ProjectID:   b.ProjectID,
			WorkspaceID: b.WorkspaceID,
			ModelAlias:  b.ModelAlias,
			Effort:      b.Effort,
		}
	} else {
		effect.DispatchID = "create"
	}
	grant, turnID := f.grant, f.scope(1)
	if action == task.Continue {
		turnID = f.scope(2) // A follow-up is its own turn.
	}
	return f.profile.Dispatch(ctx, capabilityport.DispatchParams{
		Scope: capabilityport.HandoffScope{
			Turn:  turnID,
			Grant: &grant,
		},
		Effect: effect,
	})
}

// keptBack requires that the stored operation says nothing of it was sent.
func (f *taskHandoffFixture) keptBack(t *testing.T, operation string) {
	t.Helper()
	op, err := f.task.Store.FindOperation(context.Background(), operation)
	if err != nil || op == nil || !op.Settled || op.Receipt.State != task.Rejected || op.Receipt.Code != task.NotSent {
		t.Fatal("the write was not kept back as not sent", op, err)
	}
}

func (f *taskHandoffFixture) wrote(t *testing.T, threads, turns int) {
	t.Helper()
	if f.task.Pipe.Count("thread/start") != threads || f.task.Pipe.Count("turn/start") != turns {
		t.Fatalf("provider writes: thread=%d turn=%d, want %d %d", f.task.Pipe.Count("thread/start"), f.task.Pipe.Count("turn/start"), threads, turns)
	}
}

// hooked runs hook in place of the write boundary of every client opened from now
// on, with the boundary itself to call.
func (f *taskHandoffFixture) hooked(hook func(context.Context, task.Intent, func(context.Context, task.Intent) error) error) {
	factory := f.profile.clients.New
	f.profile.clients.New = func(selected selectionclient.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (*codexclient.Client, error) {
		return factory(selected, grant, func(ctx context.Context, original task.Intent) error {
			return hook(ctx, original, dispatch)
		})
	}
}

func TestTaskHandoffCloseDefeatsLateAdmissionWithoutProviderSend(t *testing.T) {
	f := taskHandoffSetup(t, false)
	j := &taskProfileBlockedAdmission{
		TaskRuntimeTestMemory: f.task.Store,
		entered:               make(chan struct{}),
		release:               make(chan struct{}),
	}
	f.profile.admissions.AdmissionJournal = j
	done := make(chan task.Receipt, 1)
	go func() {
		receipt, _ := f.send(t, context.Background(), task.Create, "create")
		done <- receipt
	}()
	select {
	case <-j.entered:
	case <-time.After(time.Second):
		t.Fatal("admission not entered")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := f.profile.Close(ctx); err != nil {
		t.Fatal(err)
	}
	close(j.release)
	select {
	case receipt := <-done:
		if receipt.State == task.Known {
			t.Fatal("late admission accepted", receipt)
		}
	case <-time.After(time.Second):
		t.Fatal("late admission did not settle")
	}
	f.wrote(t, 0, 0)
}

func TestTaskHandoffParticipantWithdrawalDuringProviderQualificationPreventsSend(t *testing.T) {
	f := taskHandoffSetup(t, false)
	var catalogues atomic.Int32
	f.task.Pipe.Notifications = func(q taskfixture.TaskIngressTestRPC) [][]byte {
		// The first catalogue is the service's qualification. The second is inside
		// the concrete client after the durable admission.
		if q.Method == "model/list" && catalogues.Add(1) == 2 {
			f.withdrawn.Store(true)
		}
		return nil
	}
	receipt, err := f.send(t, context.Background(), task.Create, "create")
	if catalogues.Load() != 2 {
		t.Fatalf("did not reach concrete post-admission qualification: %d", catalogues.Load())
	}
	f.wrote(t, 0, 0)
	if err != nil || receipt.Code != task.NotSent {
		t.Fatal("withdrawn participant was answered as sent", receipt, err)
	}
	f.keptBack(t, "create")
}

func TestTaskHandoffParticipantWithdrawalBetweenCreateWritesRetainsOriginalThread(t *testing.T) {
	f := taskHandoffSetup(t, false)
	f.task.Pipe.Notifications = func(q taskfixture.TaskIngressTestRPC) [][]byte {
		if q.Method == "thread/start" {
			f.withdrawn.Store(true)
		}
		return nil
	}
	receipt, err := f.send(t, context.Background(), task.Create, "create")
	f.wrote(t, 1, 0)
	op, lookup := f.task.Store.FindOperation(context.Background(), "create")
	if lookup != nil || op == nil || op.Intent.OperationID != "create" || op.Lineage.ThreadID != "thread-exact" || receipt != op.Receipt {
		t.Fatal("original partial effect lost", op, lookup, receipt, err)
	}
	f.keptBack(t, "create")
	f.withdrawn.Store(false)
	again, err := f.send(t, context.Background(), task.Create, "create")
	f.wrote(t, 1, 0)
	if err != nil || again != op.Receipt {
		t.Fatal("replacement effect", again, err)
	}
}

// observe records what the provider tells of one turn, as the handoff does when
// it reads a task.
func (f *taskHandoffFixture) observe(t *testing.T, at task.Reference) {
	t.Helper()
	grant := f.grant
	err := f.profile.Read(context.Background(), capabilityport.HandoffScope{
		Turn:  f.scope(1),
		Grant: &grant,
	}, func(ctx context.Context, turnID capabilityport.HandoffTurn, route capabilityport.SelectedJournal) error {
		before, err := route.FindTask(ctx, "task")
		if err != nil {
			return err
		}
		seen, err := turnID.Observe(ctx, clientport.ObserveParams{
			Binding: before.Task.Binding(),
			At:      at,
		})
		if err != nil {
			return err
		}
		next, err := before.Task.Observe(seen.Reference, seen.Lifecycle, seen.Result)
		if err != nil {
			return err
		}
		return route.RecordObservation(ctx, repoport.RecordObservationParams{
			Snapshot: *before,
			Task:     next,
		})
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestTaskHandoffParticipantWithdrawalDuringContinueHistoryPreventsNewTurn(t *testing.T) {
	f := taskHandoffSetup(t, false)
	ctx := context.Background()
	created, err := f.send(t, ctx, task.Create, "create")
	if err != nil || created.State != task.Known {
		t.Fatal(created, err)
	}
	f.task.Pipe.Complete("turn-1")
	f.observe(t, task.Reference{
		ThreadID: "thread-exact",
		TurnID:   "turn-1",
	})
	launches := f.task.Pipe.Launches.Load()
	var listed atomic.Bool
	f.task.Pipe.Notifications = func(q taskfixture.TaskIngressTestRPC) [][]byte {
		if q.Method == "thread/turns/list" {
			listed.Store(true)
			f.withdrawn.Store(true)
		}
		return nil
	}
	receipt, err := f.send(t, ctx, task.Continue, "follow")
	if !listed.Load() {
		t.Fatal("did not reach the history of the thread", receipt, err)
	}
	f.wrote(t, 1, 1)
	// A new turn has a client of its own, and the refusal calls for no second one.
	if f.task.Pipe.Launches.Load() != launches+1 {
		t.Fatal("replacement client", f.task.Pipe.Launches.Load(), launches)
	}
	op, lookup := f.task.Store.FindOperation(ctx, "follow")
	if lookup != nil || op == nil || op.Intent.Expected.ThreadID != "thread-exact" || op.Intent.Expected.TurnID != "turn-1" || receipt != op.Receipt {
		t.Fatal("original exact parent lost", op, lookup, receipt, err)
	}
	f.keptBack(t, "follow")
}

func TestTaskHandoffContinueLoadsTheThreadOnceAndStartsOneTurn(t *testing.T) {
	f := taskHandoffSetup(t, false)
	ctx := context.Background()
	if created, err := f.send(t, ctx, task.Create, "create"); err != nil || created.State != task.Known {
		t.Fatal(created, err)
	}
	f.task.Pipe.Complete("turn-1")
	f.observe(t, task.Reference{
		ThreadID: "thread-exact",
		TurnID:   "turn-1",
	})
	receipt, err := f.send(t, ctx, task.Continue, "follow")
	if err != nil || receipt.State != task.Known || receipt.Reference != (task.Reference{
		ThreadID: "thread-exact",
		TurnID:   "turn-2",
	}) {
		t.Fatal(receipt, err)
	}
	f.wrote(t, 1, 2)
	if loads := f.task.Pipe.Count("thread/resume"); loads != 1 {
		t.Fatal("loads", loads)
	}
}

func TestTaskHandoffDispatchGuardRejectsCrossedOriginalIntent(t *testing.T) {
	for _, field := range []string{"task", "turn", "operation", "parent", "digest", "action"} {
		t.Run(field, func(t *testing.T) {
			f := taskHandoffSetup(t, false)
			f.hooked(func(ctx context.Context, original task.Intent, boundary func(context.Context, task.Intent) error) error {
				changed := original
				switch field {
				case "task":
					changed.TaskID = "other-task"
					changed.Admission.TaskID = "other-task"
				case "turn":
					changed.Admission.TurnID = "other-turn"
				case "operation":
					changed.OperationID = "other-operation"
				case "parent":
					changed.Parent = task.Parent{
						ThreadID: "other-thread",
						TurnID:   "other-parent",
					}
				case "digest":
					changed.Digest = "other-digest"
				case "action":
					changed.Action = task.Continue
				}
				return boundary(ctx, changed)
			})
			receipt, err := f.send(t, context.Background(), task.Create, "create")
			f.wrote(t, 0, 0)
			op, lookup := f.task.Store.FindOperation(context.Background(), "create")
			if lookup != nil || op == nil || op.Intent.OperationID != "create" || op.Intent.TaskID != "task" || receipt != op.Receipt {
				t.Fatal("original intent replaced or told as sent", op, lookup, receipt, err)
			}
			f.keptBack(t, "create")
		})
	}
}

// taskHandoffBoundary marks the context of the one write boundary under
// observation: what the lifetime asks beside it is not part of its order.
type taskHandoffBoundary struct{}

// taskHandoffOrder observes the ports the write boundary crosses, in order. None
// of them is called under the profile lock.
type taskHandoffOrder struct {
	repoport.AdmissionJournal
	peerport.Authority
	t      *testing.T
	f      *taskHandoffFixture
	calls  []string
	asked  int
	onCall func(call string, asked int)
}

func taskHandoffObserve(t *testing.T, f *taskHandoffFixture) *taskHandoffOrder {
	o := &taskHandoffOrder{
		AdmissionJournal: f.task.Store,
		Authority:        f.task.Authority,
		t:                t,
		f:                f,
	}
	f.profile.admissions.AdmissionJournal, f.grant.Authority = o, o
	caller := f.caller
	f.caller = func(ctx context.Context) error {
		o.log(ctx, "caller")
		return caller(ctx)
	}
	return o
}

func (o *taskHandoffOrder) log(ctx context.Context, call string) {
	if ctx.Value(taskHandoffBoundary{}) == nil {
		return
	}
	if !o.f.profile.gate.TryLock() {
		o.t.Error("profile lock held across a port call", call)
	} else {
		o.f.profile.gate.Unlock()
	}
	o.calls = append(o.calls, call)
	if call == "caller" {
		o.asked++
	}
	if o.onCall != nil {
		o.onCall(call, o.asked)
	}
}

func (o *taskHandoffOrder) FindOperation(ctx context.Context, id string) (*repoport.OperationRecord, error) {
	o.log(ctx, "lookup")
	return o.AdmissionJournal.FindOperation(ctx, id)
}

func (o *taskHandoffOrder) FindTask(ctx context.Context, id string) (*repoport.Snapshot, error) {
	o.log(ctx, "read")
	return o.AdmissionJournal.FindTask(ctx, id)
}

func (o *taskHandoffOrder) Recheck(ctx context.Context, b task.Binding) error {
	o.log(ctx, "recheck")
	return o.Authority.Recheck(ctx, b)
}

// The participant is asked last, before the route answers from memory. Before the
// first write it is asked once with the grant too.
func TestTaskHandoffDispatchRecheckOrder(t *testing.T) {
	for _, cut := range []string{"create", "message", "fenced-by-authority", "closed-by-participant", "cancelled"} {
		t.Run(cut, func(t *testing.T) {
			f := taskHandoffSetup(t, false)
			order := taskHandoffObserve(t, f)
			action := task.Create
			if cut == "message" {
				action = task.Message
			}
			checked := make(chan error, 1)
			var reached bool
			f.hooked(func(ctx context.Context, original task.Intent, boundary func(context.Context, task.Intent) error) error {
				if original.Action != action || reached {
					return boundary(ctx, original)
				}
				reached = true
				ctx = context.WithValue(ctx, taskHandoffBoundary{}, true)
				if cut == "cancelled" {
					var cancel context.CancelFunc
					ctx, cancel = context.WithCancel(ctx)
					cancel()
				}
				err := boundary(ctx, original)
				checked <- err
				return err
			})
			switch cut {
			case "fenced-by-authority":
				order.onCall = func(call string, _ int) {
					if call == "recheck" {
						f.route(t, f.scope(1)).Fence()
					}
				}
			case "closed-by-participant":
				order.onCall = func(call string, asked int) {
					if call == "caller" && asked == 2 {
						go func() { _ = f.profile.Close(context.Background()) }()
						for !f.profile.closed.Load() {
							runtime.Gosched()
						}
					}
				}
			}
			_, _ = f.send(t, context.Background(), task.Create, "create")
			if cut == "message" {
				_, _ = f.send(t, context.Background(), task.Message, "steer")
			}
			var result error
			select {
			case result = <-checked:
			case <-time.After(3 * time.Second):
				t.Fatal("dispatch recheck not reached")
			}
			want := map[string]string{
				"create":                "lookup recheck caller caller",
				"message":               "lookup read recheck caller caller",
				"fenced-by-authority":   "lookup recheck caller",
				"closed-by-participant": "lookup recheck caller caller",
				"cancelled":             "",
			}[cut]
			if got := strings.Join(order.calls, " "); got != want {
				t.Fatalf("dispatch recheck order %q, want %q", got, want)
			}
			switch cut {
			case "create", "message":
				if result != nil {
					t.Fatal(result)
				}
			default:
				withdrawn := errors.Is(result, domain.ErrUnavailable) || cut == "closed-by-participant" && errors.Is(result, context.Canceled)
				if !withdrawn || f.task.Pipe.Count("thread/start") != 0 {
					t.Fatal("withdrawn lifetime dispatched", result)
				}
			}
		})
	}
}

// The participant's read is the last wait before a provider write. Whatever
// withdraws the route during it stops that write.
func TestTaskHandoffWithholdsTheWriteWhenTheRouteBreaksDuringTheParticipantRead(t *testing.T) {
	for _, c := range []struct {
		name   string
		writes int
		asked  int
		cut    func(*testing.T, *taskHandoffFixture)
	}{
		{"unreadable", 0, 2, func(_ *testing.T, f *taskHandoffFixture) { f.task.Store.Broken.Store(true) }},
		{"fenced", 0, 2, func(t *testing.T, f *taskHandoffFixture) { f.route(t, f.scope(1)).Fence() }},
		{"between-thread-and-turn", 1, 1, func(t *testing.T, f *taskHandoffFixture) { f.route(t, f.scope(1)).Fence() }},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := taskHandoffSetup(t, false)
			order := taskHandoffObserve(t, f)
			rechecks, cut := 0, false
			f.hooked(func(ctx context.Context, original task.Intent, boundary func(context.Context, task.Intent) error) error {
				rechecks++
				if rechecks == c.writes+1 {
					order.asked = 0
					ctx = context.WithValue(ctx, taskHandoffBoundary{}, true)
				}
				return boundary(ctx, original)
			})
			order.onCall = func(call string, asked int) {
				if call == "caller" && asked == c.asked {
					cut = true
					c.cut(t, f)
				}
			}
			receipt, err := f.send(t, context.Background(), task.Create, "create")
			if !cut {
				t.Fatal("the participant read was not reached")
			}
			f.wrote(t, c.writes, 0)
			f.task.Store.Broken.Store(false)
			// An unreadable journal records no refusal: the intention stays unknown.
			if c.name != "unreadable" {
				f.keptBack(t, "create")
				return
			}
			op, lookup := f.task.Store.FindOperation(context.Background(), "create")
			if lookup != nil || op == nil || op.Settled || receipt.State == task.Known || err == nil && receipt.State != task.Uncertain {
				t.Fatal("pending intention settled", op, lookup, receipt, err)
			}
		})
	}
}

// The unfinished close is unknown to who does not wait, and its one outcome stays.
func TestTaskHandoffCloseOrderJoinsErrorsAndWaiterStaysUnknown(t *testing.T) {
	f := taskHandoffSetup(t, false)
	ctx := context.Background()
	if receipt, err := f.send(t, ctx, task.Create, "create"); err != nil || receipt.State != task.Known {
		t.Fatal(receipt, err)
	}
	c, reference := f.profile.original, task.Reference{
		ThreadID: "thread-exact",
		TurnID:   "turn-1",
	}
	if _, err := c.Observe(ctx, clientport.ObserveParams{
		Binding: f.input.Selection.Binding,
		At:      reference,
	}); err != nil {
		t.Fatal("connected original not observable", err)
	}
	original := errors.New("controlled-journal-close-unknown")
	entered, release := make(chan struct{}), make(chan struct{})
	f.profile.admissions.close = func() error {
		if _, err := c.Observe(ctx, clientport.ObserveParams{
			Binding: f.input.Selection.Binding,
			At:      reference,
		}); err == nil {
			t.Error("journal closed before its client")
		}
		if err := f.route(t, f.scope(1)).WithCurrent(ctx, func(*task.CurrentBinding) error { return nil }); err == nil {
			t.Error("journal closed before admission fenced")
		}
		close(entered)
		<-release
		return original
	}
	first := make(chan error, 1)
	go func() { first <- f.profile.Close(ctx) }()
	select {
	case <-entered:
	case err := <-first:
		t.Fatal("journal not retired", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := f.profile.Close(cancelled); !errors.Is(err, domain.ErrUnknown) {
		t.Fatal("unfinished cleanup was not unknown", err)
	}
	close(release)
	if err := <-first; !errors.Is(err, original) {
		t.Fatal(err)
	}
	for range 20 {
		if err := f.profile.Close(cancelled); !errors.Is(err, original) {
			t.Fatal("retained cleanup replaced by cancelled read", err)
		}
	}
}

// taskHandoffProvider replaces the qualification or the dispatch of the concrete
// client the handoff composes its turn over.
type taskHandoffProvider struct {
	clientport.ProfileClient
	// support runs first and names the context the concrete client qualifies in.
	support func(context.Context) (context.Context, error)
	// qualify is told of each entry of Supports, and returns what is told of its
	// completion.
	qualify  func() func(task.Capabilities, error)
	dispatch func(context.Context, func(task.Reference) error) (task.Receipt, error)
}

func (p taskHandoffProvider) Supports(ctx context.Context, b task.Binding) (capabilities task.Capabilities, err error) {
	if p.qualify != nil {
		completed := p.qualify()
		defer func() { completed(capabilities, err) }()
	}
	if p.support != nil {
		var err error
		if ctx, err = p.support(ctx); err != nil {
			return task.Capabilities{}, err
		}
	}
	return p.ProfileClient.Supports(ctx, b)
}

func (p taskHandoffProvider) DispatchObserved(ctx context.Context, input clientport.DispatchObservedParams) (task.Receipt, error) {
	d, progress, event := input.Dispatch, input.Progress, input.Record

	if p.dispatch != nil {
		return p.dispatch(ctx, progress)
	}
	return p.ProfileClient.DispatchObserved(ctx, clientport.DispatchObservedParams{
		Dispatch: d,
		Progress: progress,
		Record:   event,
	})
}

func (f *taskHandoffFixture) provider(wrapped taskHandoffProvider) {
	build := f.profile.build
	f.profile.build = func(input capabilityport.BuildParams) (capabilityport.HandoffTurn, error) {
		wrapped.ProfileClient = input.Over
		input.Over = wrapped
		return build(input)
	}
}

// taskHandoffBudget is the context of a change whose execution ends in 100 ms,
// with the end of that execution.
func taskHandoffBudget(t *testing.T) (context.Context, time.Time, <-chan struct{}) {
	t.Helper()
	budgets := budgetcap.New(time.Now, systemclock.System{})
	deadline := time.Now().Add(2100 * time.Millisecond).Truncate(time.Millisecond)
	budgeted, err := budgets.Effect(context.Background(), strconv.FormatInt(deadline.UnixMilli(), 10))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := budgeted.Context, budgeted.Cancel
	t.Cleanup(cancel)
	window := budgets.Execution(ctx)
	execution, end := window.Context, window.Cancel
	t.Cleanup(end)
	return ctx, deadline.Add(-2 * time.Second), execution.Done()
}

// taskHandoffExpiry is the clock of a budget whose execution is over only once
// expire is called, so that no window of real time decides a case. Its total
// deadline is far off.
type taskHandoffExpiry struct {
	context.Context
	end     time.Time
	over    chan struct{}
	expired atomic.Bool
}

func (x *taskHandoffExpiry) expire() {
	x.expired.Store(true)
	close(x.over)
}

func (x *taskHandoffExpiry) now() time.Time {
	if x.expired.Load() {
		return x.end
	}
	return time.Now()
}

// WithDeadline answers the execution itself for its deadline, and a real context for
// every other one.
func (x *taskHandoffExpiry) WithDeadline(parent context.Context, at time.Time) (context.Context, context.CancelFunc) {
	if !at.Equal(x.end) {
		return context.WithDeadline(parent, at)
	}
	return &taskHandoffExpiry{
		Context: parent,
		end:     x.end,
		over:    x.over,
	}, func() {}
}

func (x *taskHandoffExpiry) Deadline() (time.Time, bool) { return x.end, true }
func (x *taskHandoffExpiry) Done() <-chan struct{}       { return x.over }
func (x *taskHandoffExpiry) Err() error {
	select {
	case <-x.over:
		return context.DeadlineExceeded
	default:
		return x.Context.Err()
	}
}

type taskHandoffSettlement struct {
	repoport.AdmissionJournal
	t        *testing.T
	finished bool
}

func (j *taskHandoffSettlement) FinishTask(ctx context.Context, p repoport.FinishTaskParams) error {
	if ctx.Err() != nil {
		j.t.Error("the end of the execution cancelled settlement", ctx.Err())
	}
	j.finished = true
	return j.AdmissionJournal.FinishTask(ctx, p)
}

func TestTaskHandoffDeadlineSettlementAndLostACKRetainOriginalOperation(t *testing.T) {
	for _, mode := range []string{"ack-before-execution", "ack-after-execution", "lost-ack"} {
		t.Run(mode, func(t *testing.T) {
			f := taskHandoffSetup(t, false)
			journal := &taskHandoffSettlement{
				AdmissionJournal: f.task.Store,
				t:                t,
			}
			f.profile.admissions.AdmissionJournal = journal
			ctx, end, _ := taskHandoffBudget(t)
			reference := task.Reference{
				ThreadID: "thread-exact",
				TurnID:   "turn-1",
			}
			dispatched := 0
			bounded := func(execution context.Context) (context.Context, error) {
				if actual, ok := execution.Deadline(); !ok || !actual.Equal(end) {
					t.Error("the provider got another execution deadline", actual, end)
				}
				return execution, nil
			}
			f.provider(taskHandoffProvider{
				support: bounded,
				dispatch: func(execution context.Context, record func(task.Reference) error) (task.Receipt, error) {
					dispatched++
					_, _ = bounded(execution)
					if err := record(reference); err != nil {
						return task.Receipt{}, err
					}
					if mode != "ack-before-execution" {
						select {
						case <-execution.Done():
						case <-time.After(3 * time.Second):
							t.Error("the execution of the provider does not end")
						}
					}
					if mode == "lost-ack" {
						return task.Receipt{}, execution.Err()
					}
					return task.Receipt{
						State:     task.Known,
						Reference: reference,
						Lifecycle: task.Running,
					}, nil
				},
			})
			receipt, err := f.send(t, ctx, task.Create, "create")
			if dispatched != 1 {
				t.Fatal("not dispatched once", dispatched, receipt, err)
			}
			if mode != "lost-ack" {
				if err != nil || receipt.State != task.Known || !journal.finished {
					t.Fatal("valid ACK lost its settlement", receipt, err)
				}
				return
			}
			if receipt.State != task.Uncertain || journal.finished {
				t.Fatal("lost ACK falsely settled or refused", receipt, err)
			}
			op, err := f.task.Store.FindOperation(context.Background(), "create")
			if err != nil || op == nil || op.Settled || op.Lineage.ThreadID != "thread-exact" {
				t.Fatal(op, err)
			}
			_, _ = f.send(t, context.Background(), task.Create, "create")
			if dispatched != 1 {
				t.Fatal("unknown operation replayed")
			}
		})
	}
}

// The deadline was fixed before the change waited. One whose execution is over
// when it arrives, or ends while the provider is qualified, stores and sends
// nothing, also where the provider answers all the same.
func TestTaskHandoffExpiredExecutionReachesNoAdmissionOrProvider(t *testing.T) {
	for _, mode := range []string{"queued-create", "queued-message", "qualification-ends", "qualification-answers-late"} {
		t.Run(mode, func(t *testing.T) {
			f := taskHandoffSetup(t, false)
			ctx := context.Background()
			action, operation := task.Create, "create"
			if mode == "queued-message" {
				if receipt, err := f.send(t, ctx, task.Create, "create"); err != nil || receipt.State != task.Known {
					t.Fatal(receipt, err)
				}
				action, operation = task.Message, "steer"
			}
			before, err := f.task.Store.FindTask(ctx, "task")
			if err != nil {
				t.Fatal(err)
			}
			// The execution ends 2 s, the part kept for settlement, before the total.
			settlement := time.Now().Add(20 * time.Second).Truncate(time.Millisecond)
			expiry := &taskHandoffExpiry{
				end:  settlement.Add(-2 * time.Second),
				over: make(chan struct{}),
			}
			budgets := budgetcap.New(expiry.now, expiry)
			limited, err := turncap.New(providerclient.Client{}, budgets)
			if err != nil {
				t.Fatal(err)
			}
			f.profile.build = limited.Build
			budgeted, err := budgets.Effect(ctx, strconv.FormatInt(settlement.UnixMilli(), 10))
			if err != nil {
				t.Fatal(err)
			}
			bounded, cancel := budgeted.Context, budgeted.Cancel
			defer cancel()
			entered, completed := 0, []error{}
			var qualified task.Capabilities
			hook := taskHandoffProvider{qualify: func() func(task.Capabilities, error) {
				entered++
				return func(capabilities task.Capabilities, err error) {
					qualified, completed = capabilities, append(completed, err)
				}
			}}
			queued := strings.HasPrefix(mode, "queued")
			if !queued {
				hook.support = func(execution context.Context) (context.Context, error) {
					expiry.expire()
					if mode == "qualification-ends" {
						return execution, execution.Err()
					}
					// The provider succeeds although its deadline has passed.
					return context.WithoutCancel(execution), nil
				}
			}
			f.provider(hook)
			writes := len(f.task.Pipe.Methods())
			if queued {
				expiry.expire()
			}
			receipt, err := f.send(t, bounded, action, operation)
			after, readErr := f.task.Store.FindTask(ctx, "task")
			admitted, lookup := f.task.Store.FindOperation(ctx, operation)
			if readErr != nil || lookup != nil || receipt != (task.Receipt{}) || !errors.Is(err, domain.ErrUnavailable) {
				t.Fatal("expired change was not refused", receipt, err, readErr, lookup)
			}
			if admitted != nil {
				t.Fatal("expired change was admitted", admitted)
			}
			if (before == nil) != (after == nil) || before != nil && before.Revision != after.Revision {
				t.Fatal("expired change moved the task", before, after)
			}
			if f.task.Pipe.Count("turn/steer") != 0 || mode != "queued-message" && f.task.Pipe.Count("thread/start") != 0 {
				t.Fatal("expired change reached the provider", f.task.Pipe.Methods()[writes:])
			}
			switch mode {
			case "queued-create", "queued-message":
				if entered != 0 || len(f.task.Pipe.Methods()) != writes {
					t.Fatal("a queued change that had expired was qualified or sent", entered, f.task.Pipe.Methods()[writes:])
				}
			case "qualification-ends":
				if entered != 1 || len(completed) != 1 || !errors.Is(completed[0], context.DeadlineExceeded) {
					t.Fatal("the qualification did not end with the execution", entered, completed)
				}
			case "qualification-answers-late":
				if entered != 1 || len(completed) != 1 || completed[0] != nil || !qualified.Create {
					t.Fatal("the late qualification did not succeed", entered, completed, qualified)
				}
			}
		})
	}
}

func (*taskHandoffExpiry) WithTimeout(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, limit)
}
