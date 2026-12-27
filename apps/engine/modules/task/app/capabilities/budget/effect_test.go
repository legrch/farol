package budget

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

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

func taskBudgetAt(now time.Time) *Capability {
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
