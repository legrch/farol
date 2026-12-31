package budget

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/turn"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	progresspeer "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	"github.com/legrch/farol/apps/engine/modules/task/infra/intent"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
)

func TestTaskRequestBudgetOnlyRefusesBeforeDelegation(t *testing.T) {
	provider := &taskBudgetProviderTest{support: func(context.Context) error { return nil }, dispatch: func(context.Context, client.Dispatch, func(task.Reference) error) (task.Receipt, error) {
		t.Fatal("expired dispatch called provider")
		return task.Receipt{}, nil
	}}
	wrapped := taskBudgetTest().Provider(provider)
	total, cancel := context.WithCancel(context.Background())
	ctx := context.WithValue(total, executionKey{}, time.Now().Add(-time.Second))
	receipt, err := wrapped.DispatchObserved(ctx, client.Dispatch{}, nil, nil)
	if err != nil || receipt.State != task.Rejected || receipt.Code != "TASK_REQUEST_DEADLINE_EXPIRED" || receipt.Reference != (task.Reference{}) {
		t.Fatal("pre-effect expiry did not attest known refusal", receipt, err)
	}
	cancel()
	receipt, err = wrapped.DispatchObserved(ctx, client.Dispatch{}, nil, nil)
	if !errors.Is(err, context.Canceled) || receipt.State == task.Rejected {
		t.Fatal("parent cancellation fabricated a refusal", receipt, err)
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
	receipt, err := taskBudgetTest().Provider(provider).DispatchObserved(ctx, client.Dispatch{}, nil, nil)
	if !errors.Is(err, context.DeadlineExceeded) || receipt != (task.Receipt{}) {
		t.Fatal("spent settlement budget attested a refusal", receipt, err)
	}
}

// A one-operation journal: admission waits out the execution window, and the
// settlement must still arrive under the original total deadline.
type taskBudgetJournalTest struct {
	repo.AdmissionJournal // what no test here reaches
	t                     *testing.T
	settlement            time.Time
	execution             time.Time
	snapshot              *repo.Snapshot
	operation             *repo.Operation
	finish                bool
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

func (*taskBudgetJournalTest) Fenced() bool { return false }

func (*taskBudgetJournalTest) Unreadable() bool { return false }

func (*taskBudgetJournalTest) Invalidate(context.Context, repo.Snapshot) error { return task.ErrState }

type taskBudgetAuthorityTest struct{ binding task.Binding }

func (a taskBudgetAuthorityTest) Resolve(context.Context, task.Selection) (task.Binding, error) {
	return a.binding, nil
}

func (taskBudgetAuthorityTest) Recheck(context.Context, task.Binding) error { return nil }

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
	turns, err := turn.New(intent.Fingerprint, progresspeer.NewProgress, taskBudgetTest())
	if err != nil {
		t.Fatal(err)
	}
	service, err := turns.Build(route, taskBudgetClientTest{provider: provider}, taskBudgetAuthorityTest{binding}, true)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel, err := taskBudgetTest().Effect(context.Background(), strconv.FormatInt(deadline.UnixMilli(), 10))
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	request := capability.HandoffEffect{Action: task.Create, OperationID: "create-1", TaskID: "task", Message: "initial", Selection: task.Selection{Provider: task.Codex, ProjectID: binding.ProjectID, WorkspaceID: binding.WorkspaceID, ModelAlias: binding.ModelAlias, Effort: binding.Effort}}
	receipt, err := service.Apply(ctx, request)
	if err != nil || receipt.State != task.Rejected || receipt.Code != "TASK_REQUEST_DEADLINE_EXPIRED" || !journal.finish || calls != 0 {
		t.Fatal("admission wait allowed effect or lost original settlement", receipt, err, calls)
	}
	retained, err := route.Lookup(context.Background(), "create-1")
	if err != nil || retained.Receipt.State != task.Rejected || retained.Lineage != (task.Reference{}) || !journal.operation.Settled {
		t.Fatal("original admitted refusal was not retained", retained, err)
	}
}

// taskBudgetClientTest is the provider as the client of a lifetime.
type taskBudgetClientTest struct {
	client.ProfileClient
	provider *taskBudgetProviderTest
}

func (c taskBudgetClientTest) Supports(ctx context.Context, b task.Binding) (task.Capabilities, error) {
	return c.provider.Supports(ctx, b)
}

func (c taskBudgetClientTest) DispatchObserved(ctx context.Context, d client.Dispatch, progress func(task.Reference) error, record func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
	return c.provider.DispatchObserved(ctx, d, progress, record)
}
