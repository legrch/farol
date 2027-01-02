package budget

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	admissioncap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/admission"
	turncap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/turn"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	providerclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
)

func TestTaskRequestBudgetOnlyRefusesBeforeDelegation(t *testing.T) {
	p := &taskBudgetProviderTest{
		support: func(context.Context) error { return nil },
		dispatch: func(context.Context, clientport.Dispatch, func(task.Reference) error) (task.Receipt, error) {
			t.Fatal("expired dispatch called provider")
			return task.Receipt{}, nil
		},
	}
	wrapped := taskBudgetTest().Provider(p)
	total, cancel := context.WithCancel(context.Background())
	ctx := context.WithValue(total, executionKey{}, time.Now().Add(-time.Second))
	receipt, err := wrapped.DispatchObserved(ctx, clientport.DispatchObservedParams{
		Dispatch: clientport.Dispatch{},
		Progress: nil,
		Record:   nil,
	})
	if err != nil || receipt.State != task.Rejected || receipt.Code != "TASK_REQUEST_DEADLINE_EXPIRED" || receipt.Reference != (task.Reference{}) {
		t.Fatal("pre-effect expiry did not attest known refusal", receipt, err)
	}
	cancel()
	receipt, err = wrapped.DispatchObserved(ctx, clientport.DispatchObservedParams{
		Dispatch: clientport.Dispatch{},
		Progress: nil,
		Record:   nil,
	})
	if !errors.Is(err, context.Canceled) || receipt.State == task.Rejected {
		t.Fatal("parent cancellation fabricated a refusal", receipt, err)
	}
}

func TestTaskRequestBudgetExpiredSettlementIsNeverAKnownRefusal(t *testing.T) {
	p := &taskBudgetProviderTest{dispatch: func(context.Context, clientport.Dispatch, func(task.Reference) error) (task.Receipt, error) {
		t.Fatal("expired dispatch called provider")
		return task.Receipt{}, nil
	}}
	total, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	ctx := context.WithValue(total, executionKey{}, time.Now().Add(-3*time.Second))
	receipt, err := taskBudgetTest().Provider(p).DispatchObserved(ctx, clientport.DispatchObservedParams{
		Dispatch: clientport.Dispatch{},
		Progress: nil,
		Record:   nil,
	})
	if !errors.Is(err, context.DeadlineExceeded) || receipt != (task.Receipt{}) {
		t.Fatal("spent settlement budget attested a refusal", receipt, err)
	}
}

// A one-operation journal: admission waits out the execution window, and the
// settlement must still arrive under the original total deadline.
type taskBudgetJournalTest struct {
	repoport.AdmissionJournal // what no test here reaches
	t                         *testing.T
	settlement                time.Time
	execution                 time.Time
	snapshot                  *repoport.Snapshot
	operation                 *repoport.OperationRecord
	finish                    bool
}

func (j *taskBudgetJournalTest) FindOperation(_ context.Context, id string) (*repoport.OperationRecord, error) {
	if j.operation == nil || j.operation.Intent.OperationID != id {
		return nil, nil
	}
	out := *j.operation
	return &out, nil
}

func (j *taskBudgetJournalTest) FindTask(context.Context, string) (*repoport.Snapshot, error) {
	if j.snapshot == nil {
		return nil, nil
	}
	out := *j.snapshot
	return &out, nil
}

func (j *taskBudgetJournalTest) AdmitTask(ctx context.Context, p repoport.AdmitTaskParams) (*repoport.Admission, error) {
	// Qualification succeeded, then admission consumed the execution remainder.
	timer := time.NewTimer(time.Until(j.execution) + 10*time.Millisecond)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	j.snapshot = &repoport.Snapshot{
		Task:     p.Prepared,
		Pending:  p.Intent.OperationID,
		Revision: 1,
	}
	j.operation = &repoport.OperationRecord{
		Intent:  p.Intent,
		Receipt: task.Receipt{State: task.Uncertain},
	}
	return &repoport.Admission{
		Operation: *j.operation,
		Snapshot:  *j.snapshot,
		Claimed:   true,
	}, nil
}

func (*taskBudgetJournalTest) RecordProgress(context.Context, repoport.RecordProgressParams) error {
	return domain.ErrState
}

func (j *taskBudgetJournalTest) FinishTask(ctx context.Context, p repoport.FinishTaskParams) error {
	deadline, ok := ctx.Deadline()
	if !ok || !deadline.Equal(j.settlement) {
		j.t.Fatal("journal lost original settlement budget", deadline, j.settlement)
	}
	if ctx.Err() != nil {
		j.t.Fatal("provider context cancellation cancelled settlement")
	}
	j.finish = true
	j.operation.Receipt, j.operation.Settled = p.Receipt, true
	j.snapshot.Task, j.snapshot.Pending = p.Task, ""
	return nil
}

func (*taskBudgetJournalTest) RecordObservation(context.Context, repoport.RecordObservationParams) error {
	return domain.ErrState
}

func (*taskBudgetJournalTest) IsFenced() bool { return false }

func (*taskBudgetJournalTest) IsUnreadable() bool { return false }

type taskBudgetAuthorityTest struct {
	binding task.Binding
}

func (a taskBudgetAuthorityTest) Resolve(context.Context, task.Selection) (task.Binding, error) {
	return a.binding, nil
}

func (taskBudgetAuthorityTest) Recheck(context.Context, task.Binding) error { return nil }

func TestTaskRequestBudgetAdmissionWaitSettlesKnownPreEffectRefusal(t *testing.T) {
	binding := task.Binding{
		Provider:    task.Codex,
		ProfileID:   "profile",
		HostID:      "selected-host",
		ProjectID:   "saved-project",
		WorkspaceID: "writer",
		Project: task.Root{
			Path:               "/fixture/project",
			Device:             "1",
			Inode:              "2",
			GitCommonDirectory: "/fixture/project/.git",
		},
		Writer: task.Root{
			Path:               "/fixture/writer",
			Device:             "1",
			Inode:              "3",
			GitCommonDirectory: "/fixture/project/.git",
		},
		ModelAlias:   "selected-alias",
		Model:        "selected-runtime-model",
		Effort:       "high",
		ConfigDigest: "config-A",
	}
	deadline := time.Now().Add(2100 * time.Millisecond).Truncate(time.Millisecond)
	journal := &taskBudgetJournalTest{
		t:          t,
		settlement: deadline,
		execution:  deadline.Add(-2 * time.Second),
	}
	owner, err := admissioncap.New(journal, "task", &taskrepo.Standing{})
	if err != nil {
		t.Fatal(err)
	}
	route, err := owner.Select(task.CurrentBinding{
		OwnerID:       "owner",
		SessionID:     "authority-session",
		TaskID:        "task",
		TaskEpoch:     1,
		ParticipantID: "participant",
		TurnID:        "farol-turn-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	p := &taskBudgetProviderTest{
		support: func(context.Context) error { return nil },
		dispatch: func(context.Context, clientport.Dispatch, func(task.Reference) error) (task.Receipt, error) {
			calls++
			return task.Receipt{}, errors.New("unexpected provider call")
		},
	}
	turns, err := turncap.New(providerclient.Client{}, taskBudgetTest())
	if err != nil {
		t.Fatal(err)
	}
	service, err := turns.Build(capabilityport.BuildParams{
		Route:     route,
		Over:      taskBudgetClientTest{p: p},
		Authority: taskBudgetAuthorityTest{binding},
		Effects:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	budgeted, err := taskBudgetTest().Effect(context.Background(), strconv.FormatInt(deadline.UnixMilli(), 10))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := budgeted.Context, budgeted.Cancel
	defer cancel()
	request := capabilityport.HandoffEffect{
		Action:      task.Create,
		OperationID: "create-1",
		TaskID:      "task",
		Message:     "initial",
		Selection: task.Selection{
			Provider:    task.Codex,
			ProjectID:   binding.ProjectID,
			WorkspaceID: binding.WorkspaceID,
			ModelAlias:  binding.ModelAlias,
			Effort:      binding.Effort,
		},
	}
	receipt, err := service.Apply(ctx, request)
	if err != nil || receipt.State != task.Rejected || receipt.Code != "TASK_REQUEST_DEADLINE_EXPIRED" || !journal.finish || calls != 0 {
		t.Fatal("admission wait allowed effect or lost original settlement", receipt, err, calls)
	}
	retained, err := route.FindOperation(context.Background(), "create-1")
	if err != nil || retained.Receipt.State != task.Rejected || retained.Lineage != (task.Reference{}) || !journal.operation.Settled {
		t.Fatal("original admitted refusal was not retained", retained, err)
	}
}

// taskBudgetClientTest is the provider as the client of a lifetime.
type taskBudgetClientTest struct {
	clientport.ProfileClient
	p *taskBudgetProviderTest
}

func (c taskBudgetClientTest) Supports(ctx context.Context, b task.Binding) (task.Capabilities, error) {
	return c.p.Supports(ctx, b)
}

func (c taskBudgetClientTest) DispatchObserved(ctx context.Context, input clientport.DispatchObservedParams) (task.Receipt, error) {
	return c.p.DispatchObserved(ctx, input)
}
