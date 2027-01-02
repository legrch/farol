package budget

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

func TestTaskSurfaceDeadlineIsAbsoluteAndEarlierParentKeepsReserve(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	for _, parentBudget := range []time.Duration{time.Minute, 10 * time.Second} {
		parent, parentCancel := context.WithDeadline(context.Background(), now.Add(parentBudget))
		original := now.Add(29 * time.Second)
		// Seven seconds of prior work/queue time has already consumed the budget.
		budgeted, err := taskBudgetAt(now.Add(7*time.Second)).Effect(parent, strconv.FormatInt(original.UnixMilli(), 10))
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := budgeted.Context, budgeted.Cancel
		want := original
		if parentBudget < 29*time.Second {
			want = now.Add(parentBudget)
		}
		actual, _ := ctx.Deadline()
		window := taskBudgetAt(now).Execution(ctx)
		execution, leave := window.Context, window.Cancel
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
	if _, err := taskBudgetAt(now).Effect(parent, strconv.FormatInt(now.Add(29*time.Second).UnixMilli(), 10)); !errors.Is(err, domain.ErrUnavailable) {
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
		if budgeted, err := taskBudgetAt(now).Effect(context.Background(), millis); budgeted != nil || err != domain.ErrInvalid {
			t.Fatal("admitted", millis, err)
		}
	}
	for _, offset := range []int64{29000, 2001} {
		budgeted, err := taskBudgetAt(now).Effect(context.Background(), at(offset))
		if err != nil {
			t.Fatal(offset, err)
		}
		ctx, cancel := budgeted.Context, budgeted.Cancel
		deadline, _ := ctx.Deadline()
		if !deadline.Equal(now.Add(time.Duration(offset)*time.Millisecond)) || ctx.Value(executionKey{}) != deadline.Add(-2*time.Second) {
			t.Fatal(offset, deadline)
		}
		cancel()
	}
}
