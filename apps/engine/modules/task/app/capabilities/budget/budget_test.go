package budget

// CPU provider and journal ports only, no native execution.
import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	tasksvc "github.com/legrch/farol/apps/engine/modules/task/app/services/task"
	controlct "github.com/legrch/farol/apps/engine/modules/task/contracts/control"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	progresspeer "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	"github.com/legrch/farol/apps/engine/modules/task/infra/intent"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
)

func taskBudgetTest() *Budget { return New(time.Now, context.WithDeadline) }

type taskBudgetProviderTest struct {
	client.Provider
	support  func(context.Context) error
	dispatch func(context.Context, client.Dispatch, func(task.Reference) error) (task.Receipt, error)
}

func (p *taskBudgetProviderTest) Supports(ctx context.Context, _ task.Binding) (task.Capabilities, error) {
	if err := p.support(ctx); err != nil {
		return task.Capabilities{Create: true}, err
	}
	return task.Capabilities{Create: true}, nil
}
func (p *taskBudgetProviderTest) Dispatch(ctx context.Context, d client.Dispatch, progress func(task.Reference) error) (task.Receipt, error) {
	return p.dispatch(ctx, d, progress)
}

type taskBudgetObservedTest struct {
	client.Provider
	dispatch func(context.Context, client.Dispatch, func(task.Reference) error, func(context.Context, task.ExecutionEvent) error) (task.Receipt, error)
}

func (p *taskBudgetObservedTest) DispatchObserved(ctx context.Context, d client.Dispatch, progress func(task.Reference) error, record func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
	return p.dispatch(ctx, d, progress, record)
}

type taskBudgetReadTest struct {
	client.Provider
	want context.Context
	t    *testing.T
}

func (p *taskBudgetReadTest) Observe(ctx context.Context, _ task.Binding, ref task.Reference) (client.Observation, error) {
	if ctx != p.want {
		p.t.Fatal("observation context was replaced")
	}
	return client.Observation{Reference: ref, Lifecycle: task.Running}, nil
}

func TestTaskRequestBudgetPreservesOptionalObservationAndActualReceipt(t *testing.T) {
	readCtx := context.Background()
	plain := &taskBudgetReadTest{want: readCtx, t: t}
	if _, ok := taskBudgetTest().Provider(plain).(client.ObservedProvider); ok {
		t.Fatal("wrapper invented observed dispatch support")
	}
	ref := task.Reference{ThreadID: "thread-exact", TurnID: "turn-1"}
	executionDeadline := time.Now().Add(30 * time.Millisecond)
	total, cancel := context.WithDeadline(context.Background(), executionDeadline.Add(2*time.Second))
	defer cancel()
	ctx := context.WithValue(total, executionKey{}, executionDeadline)
	providerErr := errors.New("original lost acknowledgement")
	actual := task.Receipt{State: task.Uncertain, Reference: ref, Code: "ORIGINAL_UNKNOWN"}
	callbackCtx := context.WithValue(context.Background(), executionKey{}, "provider observation lifetime")
	progressCalls, eventCalls, dispatchCalls := 0, 0, 0
	selected := &taskBudgetObservedTest{Provider: plain, dispatch: func(execution context.Context, d client.Dispatch, progress func(task.Reference) error, record func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
		dispatchCalls++
		deadline, _ := execution.Deadline()
		if !deadline.Equal(executionDeadline) || d.Intent.OperationID != "create-1" {
			t.Fatal("original dispatch budget or identity changed")
		}
		if err := progress(ref); err != nil {
			t.Fatal(err)
		}
		if err := record(callbackCtx, task.ExecutionEvent{}); err != nil {
			t.Fatal(err)
		}
		<-execution.Done()
		return actual, providerErr
	}}
	wrapped := taskBudgetTest().Provider(selected)
	observed, ok := wrapped.(client.ObservedProvider)
	if !ok {
		t.Fatal("original observed dispatch support lost")
	}
	receipt, err := observed.DispatchObserved(ctx, client.Dispatch{Intent: task.Intent{OperationID: "create-1"}}, func(got task.Reference) error {
		progressCalls++
		if got != ref {
			t.Fatal("original lineage changed")
		}
		return nil
	}, func(got context.Context, _ task.ExecutionEvent) error {
		eventCalls++
		if got != callbackCtx {
			t.Fatal("retained observation lifetime replaced")
		}
		return nil
	})
	if receipt != actual || err != providerErr || dispatchCalls != 1 || progressCalls != 1 || eventCalls != 1 || ctx.Err() != nil {
		t.Fatal("possible effect reclassified or callbacks/settlement lost", receipt, err)
	}
	observation, err := wrapped.Observe(readCtx, task.Binding{}, ref)
	if err != nil || observation.Reference != ref {
		t.Fatal(observation, err)
	}
}

func TestTaskRequestBudgetOnlyRefusesBeforeDelegation(t *testing.T) {
	provider := &taskBudgetProviderTest{support: func(context.Context) error { return nil }, dispatch: func(context.Context, client.Dispatch, func(task.Reference) error) (task.Receipt, error) {
		t.Fatal("expired dispatch called provider")
		return task.Receipt{}, nil
	}}
	observed := &taskBudgetObservedTest{Provider: provider, dispatch: func(context.Context, client.Dispatch, func(task.Reference) error, func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
		t.Fatal("expired observed dispatch called provider")
		return task.Receipt{}, nil
	}}
	for _, selected := range []client.Provider{provider, observed} {
		wrapped := taskBudgetTest().Provider(selected)
		total, cancel := context.WithCancel(context.Background())
		ctx := context.WithValue(total, executionKey{}, time.Now().Add(-time.Second))
		call := func() (task.Receipt, error) {
			if p, ok := wrapped.(client.ObservedProvider); ok {
				return p.DispatchObserved(ctx, client.Dispatch{}, nil, nil)
			}
			return wrapped.Dispatch(ctx, client.Dispatch{}, nil)
		}
		receipt, err := call()
		if err != nil || receipt.State != task.Rejected || receipt.Code != "TASK_REQUEST_DEADLINE_EXPIRED" || receipt.Reference != (task.Reference{}) {
			t.Fatal("pre-effect expiry did not attest known refusal", receipt, err)
		}
		cancel()
		receipt, err = call()
		if !errors.Is(err, context.Canceled) || receipt.State == task.Rejected {
			t.Fatal("parent cancellation fabricated a refusal", receipt, err)
		}
	}
}

// What ends the execution early leaves the rest of the call to settle in. A
// dispatch that has not begun by then is not made.
func TestAnEndedExecutionLeavesTheCallToSettleIn(t *testing.T) {
	began, calls := make(chan struct{}), 0
	provider := &taskBudgetProviderTest{support: func(context.Context) error { return nil }, dispatch: func(execution context.Context, _ client.Dispatch, _ func(task.Reference) error) (task.Receipt, error) {
		calls++
		close(began)
		<-execution.Done()
		return task.Receipt{}, execution.Err()
	}}
	observed := &taskBudgetObservedTest{Provider: provider, dispatch: func(ctx context.Context, d client.Dispatch, progress func(task.Reference) error, _ func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
		return provider.dispatch(ctx, d, progress)
	}}
	for _, selected := range []client.Provider{provider, observed} {
		began, calls = make(chan struct{}), 0
		wrapped := taskBudgetTest().Provider(selected)
		call := func(ctx context.Context) (task.Receipt, error) {
			if p, ok := wrapped.(client.ObservedProvider); ok {
				return p.DispatchObserved(ctx, client.Dispatch{}, nil, nil)
			}
			return wrapped.Dispatch(ctx, client.Dispatch{}, nil)
		}
		over := make(chan struct{})
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		ctx = Ending(taskBudgetTest().Until(ctx, time.Now().Add(time.Minute)), over)
		go func() {
			<-began
			close(over)
		}()
		if receipt, err := call(ctx); !errors.Is(err, context.Canceled) || receipt.State == task.Rejected || ctx.Err() != nil {
			t.Fatal("a dispatch under way: ", receipt, err, ctx.Err())
		}
		if receipt, err := call(ctx); err != nil || receipt != (task.Receipt{State: task.Rejected, Code: task.NotSent}) || calls != 1 {
			t.Fatal("a dispatch after the end: ", receipt, err, calls)
		}
	}
	over := make(chan struct{})
	close(over)
	if _, err := taskBudgetTest().Provider(provider).Supports(Ending(context.Background(), over), task.Binding{}); !errors.Is(err, context.Canceled) {
		t.Fatal("a qualification after the end: ", err)
	}
}

func TestTaskRequestBudgetExpiredSettlementIsNeverAKnownRefusal(t *testing.T) {
	provider := &taskBudgetProviderTest{dispatch: func(context.Context, client.Dispatch, func(task.Reference) error) (task.Receipt, error) {
		t.Fatal("expired dispatch called provider")
		return task.Receipt{}, nil
	}}
	total, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	ctx := context.WithValue(total, executionKey{}, time.Now().Add(-3*time.Second))
	receipt, err := taskBudgetTest().Provider(provider).Dispatch(ctx, client.Dispatch{}, nil)
	if !errors.Is(err, context.DeadlineExceeded) || receipt != (task.Receipt{}) {
		t.Fatal("spent settlement budget attested a refusal", receipt, err)
	}
}

// A one-operation journal: admission waits out the execution window, and the
// settlement must still arrive under the original total deadline.
type taskBudgetJournalTest struct {
	t          *testing.T
	settlement time.Time
	execution  time.Time
	snapshot   *repo.Snapshot
	operation  *repo.Operation
	finish     bool
}

func (j *taskBudgetJournalTest) Lookup(_ context.Context, id string) (*repo.Operation, error) {
	if j.operation == nil || j.operation.Intent.OperationID != id {
		return nil, nil
	}
	out := *j.operation
	return &out, nil
}
func (j *taskBudgetJournalTest) Read(context.Context, string) (*repo.Snapshot, error) {
	if j.snapshot == nil {
		return nil, nil
	}
	out := *j.snapshot
	return &out, nil
}
func (j *taskBudgetJournalTest) Admit(ctx context.Context, i task.Intent, _ uint64, prepared task.Task) (*repo.Admission, error) {
	// Qualification succeeded, then admission consumed the execution remainder.
	timer := time.NewTimer(time.Until(j.execution) + 10*time.Millisecond)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	j.snapshot = &repo.Snapshot{Task: prepared, Pending: i.OperationID, Revision: 1}
	j.operation = &repo.Operation{Intent: i, Receipt: task.Receipt{State: task.Uncertain}}
	return &repo.Admission{Operation: *j.operation, Snapshot: *j.snapshot, Claimed: true}, nil
}
func (*taskBudgetJournalTest) Progress(context.Context, string, task.Reference) error {
	return task.ErrState
}
func (j *taskBudgetJournalTest) Finish(ctx context.Context, _ string, receipt task.Receipt, next task.Task) error {
	deadline, ok := ctx.Deadline()
	if !ok || !deadline.Equal(j.settlement) {
		j.t.Fatal("journal lost original settlement budget", deadline, j.settlement)
	}
	if ctx.Err() != nil {
		j.t.Fatal("provider context cancellation cancelled settlement")
	}
	j.finish = true
	j.operation.Receipt, j.operation.Settled = receipt, true
	j.snapshot.Task, j.snapshot.Pending = next, ""
	return nil
}
func (*taskBudgetJournalTest) Observe(context.Context, repo.Snapshot, task.Task) error {
	return task.ErrState
}
func (*taskBudgetJournalTest) Fenced() bool                                    { return false }
func (*taskBudgetJournalTest) Unreadable() bool                                { return false }
func (*taskBudgetJournalTest) Invalidate(context.Context, repo.Snapshot) error { return task.ErrState }

type taskBudgetAuthorityTest struct{ binding task.Binding }

func (a taskBudgetAuthorityTest) Resolve(context.Context, task.Selection) (task.Binding, error) {
	return a.binding, nil
}
func (taskBudgetAuthorityTest) Recheck(context.Context, task.Binding) error      { return nil }
func (taskBudgetAuthorityTest) RecheckParent(context.Context, task.Parent) error { return nil }

func TestTaskRequestBudgetAdmissionWaitSettlesKnownPreEffectRefusal(t *testing.T) {
	binding := task.Binding{Provider: task.Codex, ProfileID: "profile", HostID: "selected-host", ProjectID: "saved-project", WorkspaceID: "writer", Project: task.Root{Path: "/fixture/project", Device: "1", Inode: "2", GitCommonDirectory: "/fixture/project/.git"}, Writer: task.Root{Path: "/fixture/writer", Device: "1", Inode: "3", GitCommonDirectory: "/fixture/project/.git"}, ModelAlias: "selected-alias", Model: "selected-runtime-model", Effort: "high", ConfigDigest: "config-A"}
	deadline := time.Now().Add(2100 * time.Millisecond).Truncate(time.Millisecond)
	journal := &taskBudgetJournalTest{t: t, settlement: deadline, execution: deadline.Add(-2 * time.Second)}
	owner, err := taskrepo.New(journal, "task")
	if err != nil {
		t.Fatal(err)
	}
	route, err := owner.Select(task.CurrentBinding{OwnerID: "owner", SessionID: "authority-session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "farol-turn-1"})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	provider := &taskBudgetProviderTest{support: func(context.Context) error { return nil }, dispatch: func(context.Context, client.Dispatch, func(task.Reference) error) (task.Receipt, error) {
		calls++
		return task.Receipt{}, errors.New("unexpected provider call")
	}}
	service, err := tasksvc.NewOwned(route, taskBudgetAuthorityTest{binding}, map[task.Provider]client.Provider{task.Codex: taskBudgetTest().Provider(provider)}, nil, intent.Fingerprint, progresspeer.NewProgress)
	if err != nil {
		t.Fatal(err)
	}
	control, err := controlct.New(service)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel, err := taskBudgetTest().Effect(context.Background(), strconv.FormatInt(deadline.UnixMilli(), 10))
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	request := controlct.CreateRequest{OperationID: "create-1", TaskID: "task", Message: "initial", Selection: controlct.Selection{Provider: controlct.Codex, ProjectID: binding.ProjectID, WorkspaceID: binding.WorkspaceID, ModelAlias: binding.ModelAlias, Effort: binding.Effort}, Parent: controlct.Parent{ThreadID: "parent", TurnID: "parent-turn"}}
	out, err := control.Create(ctx, request)
	if err != nil || out == nil || out.OperationID != "create-1" || out.Receipt.State != controlct.Rejected || out.Receipt.Code != "TASK_REQUEST_DEADLINE_EXPIRED" || !journal.finish || calls != 0 {
		t.Fatal("admission wait allowed effect or lost original settlement", out, err, calls)
	}
	retained, err := control.Operation(context.Background(), controlct.OperationRequest{OperationID: "create-1"})
	if err != nil || retained.Receipt.State != controlct.Rejected || retained.Lineage != (controlct.Reference{}) || !journal.operation.Settled {
		t.Fatal("original admitted refusal was not retained", retained, err)
	}
}

func TestTaskSurfaceDeadlineIsAbsoluteAndEarlierParentKeepsReserve(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	for _, parentBudget := range []time.Duration{time.Minute, 10 * time.Second} {
		parent, parentCancel := context.WithDeadline(context.Background(), now.Add(parentBudget))
		original := now.Add(29 * time.Second)
		// Seven seconds of prior work/queue time has already consumed the budget.
		ctx, cancel, err := taskBudgetAt(now.Add(7*time.Second)).Effect(parent, strconv.FormatInt(original.UnixMilli(), 10))
		if err != nil {
			t.Fatal(err)
		}
		want := original
		if parentBudget < 29*time.Second {
			want = now.Add(parentBudget)
		}
		actual, _ := ctx.Deadline()
		execution, leave := taskBudgetAt(now).Execution(ctx)
		exec, _ := execution.Deadline()
		wantExecution := original.Add(-2 * time.Second)
		if now.Add(parentBudget).Before(wantExecution) {
			wantExecution = now.Add(parentBudget)
		}
		if !actual.Equal(want) || !exec.Equal(wantExecution) || ctx.Value(executionKey{}) != original.Add(-2*time.Second) {
			t.Fatal("deadline was renewed or reserve lost", actual, exec, want)
		}
		leave()
		cancel()
		parentCancel()
	}
	parent, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := taskBudgetAt(now).Effect(parent, strconv.FormatInt(now.Add(29*time.Second).UnixMilli(), 10)); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation was reclassified as input refusal", err)
	}
}

func taskBudgetAt(now time.Time) *Budget {
	return New(func() time.Time { return now }, context.WithDeadline)
}

func TestEffectAdmitsOnlyACanonicalDeadlineInsideItsWindow(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	at := func(offset int64) string { return strconv.FormatInt(now.UnixMilli()+offset, 10) }
	for _, millis := range []string{"", "0", "-1", "+" + at(29000), "0" + at(29000), at(29000) + " ", "1.5", "9223372036854775808", at(29001), at(2000), at(0), at(-1)} {
		if ctx, cancel, err := taskBudgetAt(now).Effect(context.Background(), millis); ctx != nil || cancel != nil || err != task.ErrInvalid {
			t.Fatal("admitted", millis, err)
		}
	}
	for _, offset := range []int64{29000, 2001} {
		ctx, cancel, err := taskBudgetAt(now).Effect(context.Background(), at(offset))
		if err != nil {
			t.Fatal(offset, err)
		}
		deadline, _ := ctx.Deadline()
		if !deadline.Equal(now.Add(time.Duration(offset)*time.Millisecond)) || ctx.Value(executionKey{}) != deadline.Add(-2*time.Second) {
			t.Fatal(offset, deadline)
		}
		cancel()
	}
}

func TestProviderRefusesQualificationEvidenceAfterExecutionExpired(t *testing.T) {
	now := time.Now()
	ctx := context.WithValue(context.Background(), executionKey{}, now.Add(time.Hour))
	clock := now
	budget := New(func() time.Time { return clock }, context.WithDeadline)
	qualified := 0
	wrapped := budget.Provider(&taskBudgetProviderTest{support: func(context.Context) error {
		qualified++
		clock = now.Add(2 * time.Hour)
		return nil
	}})
	for _, calls := range []int{1, 1} {
		capabilities, err := wrapped.Supports(ctx, task.Binding{})
		if !errors.Is(err, context.DeadlineExceeded) || capabilities != (task.Capabilities{}) || qualified != calls {
			t.Fatal("expired execution qualified", capabilities, err, qualified)
		}
	}
	providerErr := errors.New("qualification unavailable")
	clock = now
	wrapped = budget.Provider(&taskBudgetProviderTest{support: func(context.Context) error { return providerErr }})
	if capabilities, err := wrapped.Supports(ctx, task.Binding{}); err != providerErr || !capabilities.Create {
		t.Fatal("provider refusal replaced", capabilities, err)
	}
}

func TestALeaseOnlyShortensTheExecution(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	b := taskBudgetAt(now)
	total, cancel, err := b.Effect(context.Background(), strconv.FormatInt(now.Add(29*time.Second).UnixMilli(), 10))
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	for lease, want := range map[time.Duration]time.Duration{15 * time.Second: 13 * time.Second, time.Minute: 27 * time.Second} {
		leased := b.Until(total, now.Add(lease))
		// The settlement of an effect outlives its call, and so does this limit.
		execution, leave := b.Execution(context.WithoutCancel(leased))
		if end, _ := execution.Deadline(); !end.Equal(now.Add(want)) {
			t.Fatal(lease, end)
		}
		leave()
		if end, _ := leased.Deadline(); !end.Equal(now.Add(29 * time.Second)) {
			t.Fatal("the time to settle moved", end)
		}
	}
	// Stored when the lease is nearly over: nothing is sent, and that is known.
	late := b.Until(total, now.Add(time.Second))
	receipt, err := b.Provider(&taskBudgetProviderTest{}).Dispatch(late, client.Dispatch{}, nil)
	if err != nil || receipt.State != task.Rejected || receipt.Code != "TASK_REQUEST_DEADLINE_EXPIRED" {
		t.Fatal(receipt, err)
	}
}
